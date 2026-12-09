# Runs a script on a pseudo terminal that types $IN, one line per prompt. Usage: OUT=F ERR=F IN=TEXT python3 pty-run.py SCRIPT ARGS...
import os, pty, sys, time, signal
signal.alarm(30)
script, args = sys.argv[1], sys.argv[2:]
pid, fd = pty.fork()
if pid == 0:
    os.execvp('sh', ['sh', '-c', 'exec sh "$0" "$@" >"$OUT" 2>"$ERR"', script] + args)
answered = 0
for line in os.environ['IN'].encode().decode('unicode_escape').splitlines(True):
    # Answer only after the next prompt ("...?") is on stderr (#168): a fixed sleep raced the script on slow
    # runners. The wait is bounded; on timeout the answer goes anyway and the test then fails on its checks.
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        try:
            with open(os.environ['ERR'], 'rb') as f:
                asked = f.read().count(b'?')
        except OSError:
            asked = 0
        if asked > answered:
            break
        time.sleep(0.05)
    answered += 1
    os.write(fd, line.encode())
try:
    while os.read(fd, 1024):
        pass
except OSError:
    pass
_, st = os.waitpid(pid, 0)
sys.exit(os.waitstatus_to_exitcode(st))
