#!/usr/bin/env bats
# Tests for apps/node-control/scripts/probe.sh (process selection) and the argument checks of measure-memory.sh and
# parity.sh, with a fake /proc and a fake fly. No Fly needed. Ported from
# apps/node-control/scripts/test_measure_memory.sh (ADR 0004).

setup() {
  load ../helpers
  dir="$REPO/apps/node-control/scripts"
  t="$BATS_TEST_TMPDIR"
  BINP=/usr/local/bin/node-control
}

mkproc() { # mkproc <root> <pid> <exe> <comm> <cmdline> <rss>
  mkdir -p "$1/$2"
  ln -s "$3" "$1/$2/exe"
  echo "$4" > "$1/$2/comm"
  printf '%s' "$5" > "$1/$2/cmdline"
  printf 'Name:\t%s\nVmRSS:\t%s kB\n' "$4" "$6" > "$1/$2/status"
}
mkmem() { printf 'MemTotal:       250000 kB\nMemAvailable:   120000 kB\n' > "$1/meminfo"; }

# a decoy whose command line mentions node-control and has a LOWER pid and a tiny RSS
decoys() {
  r=$t/one
  mkdir -p "$r"
  mkmem "$r"
  mkproc "$r" 7 /bin/busybox sh "sh -c case */node-control* in" 900
  mkproc "$r" 12 "$BINP" node-control "$BINP" 150000
  mkproc "$r" 100 /bin/busybox sleep "sh -c sleep 60 # /usr/local/bin/node-control" 400
}

probe() { PROC_ROOT=$1 BIN=$BINP sh "$dir/probe.sh"; }

@test "a decoy is ignored and the real process is picked" {
  decoys
  run probe "$t/one"
  assert_success
  assert_output "12 node-control 150000 120000 250000"
}

@test "only decoys: an error, never a guess" {
  r=$t/none
  mkdir -p "$r"
  mkmem "$r"
  mkproc "$r" 7 /bin/busybox sh "sh -c node-control" 900
  run probe "$r"
  assert_failure
}

@test "two real processes: an error" {
  r=$t/two
  mkdir -p "$r"
  mkmem "$r"
  mkproc "$r" 12 "$BINP" node-control x 150000
  mkproc "$r" 13 "$BINP" node-control x 150000
  run probe "$r"
  assert_failure
}

@test "the old cmdline-text lookup would have chosen the decoy (the bug probe.sh fixes)" {
  decoys
  old=""
  for p in "$t"/one/[0-9]*; do
    case "$(tr '\0' ' ' < "$p/cmdline" 2> /dev/null)" in
      */node-control*)
        old="${p##*/}"
        break
        ;;
    esac
  done
  [ "$old" = 100 ]
}

@test "arguments that start with - are refused" {
  run sh "$dir/measure-memory.sh" --help
  assert_failure 2
  run sh "$dir/measure-memory.sh" app 5 -oBad
  assert_failure 2
  run sh "$dir/parity.sh" -x http://127.0.0.1
  assert_failure 2
  run sh "$dir/parity.sh" http://127.0.0.1 -x
  assert_failure 2
}

@test "end to end with a fake fly: PASS prints the pid and comm" {
  decoys
  mkdir -p "$t/bin"
  cat > "$t/bin/fly" << FAKE
#!/bin/sh
PROC_ROOT=$t/one BIN=$BINP exec sh -c "\$6"
FAKE
  chmod +x "$t/bin/fly"
  run env PATH="$t/bin:$PATH" sh "$dir/measure-memory.sh" app 1
  assert_success
  assert_output --partial 'pid 12 (node-control)'
}
