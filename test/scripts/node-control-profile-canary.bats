#!/usr/bin/env bats
# Tests for apps/node-control/scripts/profile-canary.sh against local fake servers (python3 http.server on
# 127.0.0.1). No other network. SCRIPT=<path> runs the tests against another copy of the script (for mutation
# checks). Ported from apps/node-control/scripts/test_profile_canary.sh (ADR 0004).

setup() {
  load ../helpers
  command -v python3 > /dev/null 2>&1 || skip "python3 is not installed"
  script=${SCRIPT:-$REPO/apps/node-control/scripts/profile-canary.sh}
  [ -f "$script" ] || fail "script missing: $script"
  t="$BATS_TEST_TMPDIR"
  pids=""
  # a fake secret in the shape the script wants (digits, a dot, a token), built at run time so that no key-like
  # literal is in the source
  SECRET="12345.$(printf 'AbCdEf')_gh-IJ"
  BODY_MARKER=PROFILE-BODY-MARKER-7f3a
}

teardown() { stopall; }

stopall() {
  for p in $pids; do { kill "$p" && wait "$p"; } 2> /dev/null || true; done
  pids=""
}

await_port() {
  local i=0
  while [ ! -s "$t/$1.port" ] && [ $i -lt 50 ]; do sleep 0.1; i=$((i + 1)); done
}

# fake <name> <body> [status]: serves <body> at /sub/<SECRET> on a free loopback port; the port is in $t/<name>.port
fake() {
  rm -f "$t/$1.port" "$t/$1.port.hits"
  printf '%s' "$2" > "$t/$1.body"
  python3 - "$t/$1.body" "$t/$1.port" "$SECRET" "${3:-200}" 3>&- << 'PY' &
import sys, http.server
body_path, port_path, secret, status = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4])
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        open(port_path + ".hits", "a").write("x")
        ok = self.path == "/sub/" + secret and self.headers.get("User-Agent") == "profile-canary"
        data = open(body_path, "rb").read() if ok else b"no"
        self.send_response(status if ok else 404)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H)
open(port_path, "w").write(str(s.server_address[1]))
s.serve_forever()
PY
  pids="$pids $!"
  await_port "$1"
}

# redirect <name>: answers every request with a 302 to a dead port
redirect() {
  rm -f "$t/$1.port"
  python3 - "$t/$1.port" 3>&- << 'PY' &
import sys, http.server
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(302); self.send_header("Location", "http://127.0.0.1:1/x")
        self.send_header("Content-Length", "0"); self.end_headers()
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H)
open(sys.argv[1], "w").write(str(s.server_address[1]))
s.serve_forever()
PY
  pids="$pids $!"
  await_port "$1"
}

port() { cat "$t/$1.port"; }

# canary <direct-port> <link-port> [secret]: runs the script with the test hooks; stdout in $t/out, both in $t/all
canary() {
  rc=0
  CANARY_TEST=1 CANARY_DIRECT_PORT=$1 CANARY_LINK_PORT=$2 CANARY_LINK_SCHEME=http \
    sh "$script" http://127.0.0.1 127.0.0.1 "${3:-$SECRET}" > "$t/out" 2> "$t/err" || rc=$?
  cat "$t/out" "$t/err" > "$t/all"
}
count() { grep -c -- "$1" "$2" || true; }

@test "the same body: OK, exit 0" {
  fake a "$BODY_MARKER profile one"
  fake b "$BODY_MARKER profile one"
  canary "$(port a)" "$(port b)"
  [ "$rc" -eq 0 ]
  [ "$(count '^OK' "$t/out")" -ge 1 ]
}

@test "a different body: MISMATCH, exit 1, two short different hashes, no secret and no body" {
  fake a "$BODY_MARKER profile one"
  fake c "$BODY_MARKER profile TWO"
  canary "$(port a)" "$(port c)"
  [ "$rc" -eq 1 ]
  [ "$(count MISMATCH "$t/out")" -ge 1 ]
  h1=$(grep -o 'direct=[0-9a-f]*' "$t/out" | cut -d= -f2)
  h2=$(grep -o 'link=[0-9a-f]*' "$t/out" | cut -d= -f2)
  [ -n "$h1" ] && [ -n "$h2" ]
  [ "${#h1}" -le 16 ]
  [ "$h1" != "$h2" ]
  [ "$(count "$SECRET" "$t/all")" -eq 0 ]
  [ "$(count AbCdEf "$t/all")" -eq 0 ]
  [ "$(count "$BODY_MARKER" "$t/all")" -eq 0 ]
  [ "$(count profile "$t/all")" -eq 0 ]
}

@test "a side that is down: exit 2, no OK, no secret" {
  fake a "$BODY_MARKER profile one"
  fake b "$BODY_MARKER profile one"
  pa=$(port a)
  pb=$(port b)
  stopall
  canary "$pa" "$pb"
  [ "$rc" -eq 2 ]
  [ "$(count "$SECRET" "$t/all")" -eq 0 ]
  fake a "$BODY_MARKER profile one"
  canary "$(port a)" 1
  [ "$rc" -eq 2 ]
  [ "$(count '^OK' "$t/out")" -eq 0 ]
}

@test "a failing status (HTTP 500) is an error, not a comparison" {
  fake e "$BODY_MARKER profile one" 500
  fake f "$BODY_MARKER profile one" 500
  canary "$(port e)" "$(port f)"
  [ "$rc" -eq 2 ]
}

@test "a redirect is not followed, and not taken for a profile" {
  fake a "$BODY_MARKER profile one"
  redirect r1
  redirect r2
  canary "$(port a)" "$(port r1)"
  [ "$rc" -eq 2 ]
  [ "$(count '^OK' "$t/out")" -eq 0 ]
  canary "$(port r1)" "$(port a)"
  [ "$rc" -eq 2 ]
  # two empty bodies are not a match
  canary "$(port r1)" "$(port r2)"
  [ "$rc" -eq 2 ]
  [ "$(count '^OK' "$t/out")" -eq 0 ]
}

@test "an empty 200 body is not a profile, even when both sides agree" {
  fake a "$BODY_MARKER profile one"
  fake g ""
  fake h ""
  canary "$(port g)" "$(port h)"
  [ "$rc" -eq 2 ]
  [ "$(count '^OK' "$t/out")" -eq 0 ]
  canary "$(port a)" "$(port h)"
  [ "$rc" -eq 2 ]
}

@test "the test hooks are ignored unless CANARY_TEST=1: the fake sees no request" {
  fake m "$BODY_MARKER profile one"
  pm=$(port m)
  CANARY_DIRECT_PORT="$pm" CANARY_LINK_PORT="$pm" CANARY_LINK_SCHEME=http \
    sh "$script" http://127.0.0.1 127.0.0.1 "$SECRET" > "$t/out" 2> "$t/err" || true
  [ "$(count '^OK' "$t/out")" -eq 0 ]
  [ ! -s "$t/m.port.hits" ]
}

@test "the secret can come from CANARY_SECRET or stdin instead of the argument list" {
  fake a "$BODY_MARKER profile one"
  fake k "$BODY_MARKER profile one"
  export CANARY_TEST=1 CANARY_DIRECT_PORT CANARY_LINK_PORT CANARY_LINK_SCHEME=http
  CANARY_DIRECT_PORT=$(port a)
  CANARY_LINK_PORT=$(port k)
  run env CANARY_SECRET=$SECRET sh "$script" http://127.0.0.1 127.0.0.1
  assert_success
  run sh -c 'printf "%s\n" "$1" | sh "$2" http://127.0.0.1 127.0.0.1 -' _ "$SECRET" "$script"
  assert_success
  # without a trailing newline
  run sh -c 'printf "%s" "$1" | sh "$2" http://127.0.0.1 127.0.0.1 -' _ "$SECRET" "$script"
  assert_success
  run sh -c 'printf "x\n" | sh "$1" http://127.0.0.1 127.0.0.1 -' _ "$script"
  assert_failure 2
}

@test "control characters are refused (a newline hides a second line from line-based checks)" {
  nl=$'\n'
  export CANARY_DIRECT_PORT=1
  run sh "$script" "http://127.0.0.1${nl}x" 127.0.0.1 "$SECRET"
  assert_failure 2
  run sh "$script" http://127.0.0.1 "127.0.0.1${nl}evil.example" "$SECRET"
  assert_failure 2
  run sh "$script" http://127.0.0.1 127.0.0.1 "$SECRET${nl}x"
  assert_failure 2
  run sh "$script" http://127.0.0.1 127.0.0.1 "$SECRET$(printf '\001')"
  assert_failure 2
}

@test "argument checks: exit 2, nothing fetched, a rejected secret is not echoed" {
  export CANARY_DIRECT_PORT=1
  for args in "" "http://127.0.0.1 127.0.0.1" "-x 127.0.0.1 $SECRET" "http://127.0.0.1 -bad.example $SECRET" \
    "http://127.0.0.1 bad_host $SECRET" "http://127.0.0.1 127.0.0.1 nosecret" "http://127.0.0.1 127.0.0.1 12.a/b" \
    "ftp://127.0.0.1 127.0.0.1 $SECRET" "http://127.0.0.1/path 127.0.0.1 $SECRET" \
    "http://127.0.0.1 127.0.0.1 $SECRET extra"; do
    # shellcheck disable=SC2086 # the words are the arguments
    run sh "$script" $args
    assert_failure 2
  done
  run sh "$script" http://127.0.0.1 127.0.0.1 'secret-with-no-dot'
  refute_output --partial 'secret-with-no-dot'
}
