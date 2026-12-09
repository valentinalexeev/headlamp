#!/usr/bin/env bats
# Tests for scripts/tasks.sh. No network: curl and sops are the fakes in tasks/bin (curl is a small stateful
# node-control); jq is real. Ported from scripts/test/tasks/run.sh (ADR 0004).

bats_require_minimum_version 1.5.0

setup() {
  load ../helpers
  command -v jq > /dev/null 2>&1 || skip "jq is not installed"
  script="$REPO/scripts/tasks.sh"
  T="$BATS_TEST_TMPDIR"
  SCRATCH="$T/tmp"
  # the canned decrypted output lives here, outside every place that is scanned
  SOPSFIX="$T/sopsfix"
  mkdir -p "$SCRATCH" "$SOPSFIX"
  export FIX="$T/fix" CALLS="$T/calls" ARGV="$T/argv" LEAK="$T/leak" FIRSTARG="$T/firstarg"
  export CANARY='canary-s3cr3t-value'
  export TMPDIR="$SCRATCH" SOPSOUT="$SOPSFIX/out.json" PATH="$REPO/test/scripts/tasks/bin:$PATH"
  export NODE_CONTROL_URL="http://nc.example.test/"
  unset TASKS_FILE TASKS_SCRIPTS_DIR TASKS_SECRETS_FILE

  W="$T/work"
  CFG="$W/tasks.json"
  SD="$W/scripts"
  SEC="$W/secrets.sops.yaml"
  mkdir -p "$SD"
  # a script with quotes, a newline, a backslash and a non-ASCII letter; no trailing newline on the second one
  printf 'const s = "it'"'"'s \\"quoted\\"";\n// caf\303\251 \\n done\n' > "$SD/check-balance.js"
  printf 'export default 1' > "$SD/other.js"
  cat > "$CFG" << 'JSON'
{"tasks": {
  "balance": {"script": "check-balance.js", "every": "6h", "secrets": ["API_TOKEN"]},
  "other": {"script": "other.js", "every": "1h"}
}}
JSON
  sops_out "{\"API_TOKEN\":\"$CANARY\",\"PING_URL\":\"https://example.com/ping/$CANARY\"}"
  printf 'secrets: encrypted-placeholder\n' > "$SEC"
  A=(--file "$CFG" --scripts "$SD")
  reset
}

sops_out() { printf '%s' "$1" > "$SOPSFIX/out.json"; }
# reset: a fresh fake node-control with no config and empty logs
reset() {
  rm -rf "$FIX"
  mkdir -p "$FIX"
  : > "$CALLS"
  : > "$ARGV"
  : > "$LEAK"
  : > "$FIRSTARG"
}
# stored: a node-control with an empty config that already holds the API_TOKEN secret
stored() {
  reset
  echo '{"config":{"tasks":{}},"scripts":{},"secrets":["API_TOKEN"]}' > "$FIX/state.json"
}
# force KEY STATUS [BODY]: the fake answers KEY (METHOD_path) with STATUS and BODY
force() {
  printf '%s' "$2" > "$FIX/force.$1.status"
  printf '%s' "${3:-}" > "$FIX/force.$1.body"
}
# tasks ARGS: runs the client, stdout in $T/out, stderr in $T/err, exit status in $rc
tasks() {
  rc=0
  sh "$script" "$@" > "$T/out" 2> "$T/err" < /dev/null || rc=$?
}
has() { grep -q -e "$1" "$2"; }
order() { tr '\n' ',' < "$CALLS"; }
nputs() { grep -c '^PUT /tasks/config' "$CALLS" | tr -d ' '; }
# no_leak: the canary is not in stdout, stderr, argv, the call log, any temp file or the fake server's disk
no_leak() {
  local f
  for f in "$T/out" "$T/err" "$ARGV" "$CALLS"; do
    run ! grep -q -e "$CANARY" "$f"
  done
  [ ! -s "$LEAK" ]
  run ! grep -rq -e "$CANARY" "$SCRATCH"
  # the fake keeps names, lengths and a checksum only
  run ! grep -rq -e "$CANARY" "$FIX"
}
# runtty INPUT ARGS...: runs the client on a pseudo terminal that types INPUT
runtty() {
  local in=$1
  shift
  rc=0
  OUT="$T/out" ERR="$T/err" IN="$in" python3 "$REPO/test/scripts/tasks/pty-run.py" "$script" "$@" || rc=$?
}
needs_python() { command -v python3 > /dev/null 2>&1 || skip "python3 is not available: pty prompt tests"; }

# --- check

@test "check without the secret stored exits 2 and shows the server's problems" {
  tasks check "${A[@]}"
  [ "$rc" = 2 ]
  has 'secret API_TOKEN is not stored' "$T/err"
}

@test "check ok exits 0 with counts, one dry-run call, and stores nothing" {
  stored
  tasks check "${A[@]}"
  [ "$rc" = 0 ]
  has '^ok: tasks +2 ~0 -0, scripts +2 ~0 -0' "$T/out"
  [ "$(order)" = "PUT /tasks/config?dry_run=1," ]
  [ "$(jq -r '.config.tasks | length' "$FIX/state.json")" = 0 ]
}

@test "check reports a 422 body with its problems, exit 2" {
  force PUT_tasks_config 422 '{"error":"invalid config","problems":["task balance: every must be at least 1m","task x: unknown field"]}'
  tasks check "${A[@]}"
  [ "$rc" = 2 ]
  has 'every must be at least 1m' "$T/err"
  has 'task x: unknown field' "$T/err"
  has 'HTTP 422' "$T/err"
}

@test "check 413 exits 2" {
  force PUT_tasks_config 413 '{"error":"script too large"}'
  tasks check "${A[@]}"
  [ "$rc" = 2 ]
  has 'script too large' "$T/err"
}

@test "check with a missing local script exits 2 naming it, sends nothing" {
  stored
  rm "$SD/other.js"
  tasks check "${A[@]}"
  [ "$rc" = 2 ]
  has 'script not found: other.js' "$T/err"
  [ ! -s "$CALLS" ]
}

@test "only the referenced scripts are sent (an unreferenced file is ignored)" {
  stored
  printf 'unused' > "$SD/unreferenced.js"
  tasks check "${A[@]}"
  has '^ok: tasks +2 ~0 -0, scripts +2 ~0 -0' "$T/out"
}

@test "a task naming ../evil.js exits 2 locally" {
  echo '{"tasks":{"t":{"script":"../evil.js","every":"1h"}}}' > "$W/evil.json"
  tasks check --file "$W/evil.json" --scripts "$SD"
  [ "$rc" = 2 ]
  has 'not a plain file name' "$T/err"
  [ ! -s "$CALLS" ]
}

@test "a missing config file, or one that is not an object, exits 2" {
  tasks check --file "$W/none.json" --scripts "$SD"
  [ "$rc" = 2 ]
  printf '[1]' > "$W/arr.json"
  tasks check --file "$W/arr.json" --scripts "$SD"
  [ "$rc" = 2 ]
}

# --- push, diff

@test "diff before a push exits 1 and lists + task/script lines" {
  stored
  tasks diff "${A[@]}"
  [ "$rc" = 1 ]
  has '^+ task balance$' "$T/out"
  has '^+ task other$' "$T/out"
  has '^+ script check-balance.js$' "$T/out"
  has '^+ script other.js$' "$T/out"
}

@test "push --yes: dry run, real put, verifying dry run; the stored script is byte-exact" {
  stored
  tasks push "${A[@]}" --yes
  [ "$rc" = 0 ]
  has 'stored: 2 tasks' "$T/err"
  has 'verified' "$T/err"
  [ "$(order)" = "PUT /tasks/config?dry_run=1,PUT /tasks/config,PUT /tasks/config?dry_run=1," ]
  # quotes, newline, backslash, non-ASCII
  jq -e --rawfile s "$SD/check-balance.js" '.scripts["check-balance.js"] == $s' "$FIX/state.json"
}

@test "after a push: diff is empty, the same push is a no-op, changes show as ~ and -" {
  stored
  tasks push "${A[@]}" --yes
  tasks diff "${A[@]}"
  [ "$rc" = 0 ]
  [ ! -s "$T/out" ]

  : > "$CALLS"
  tasks push "${A[@]}" --yes
  [ "$rc" = 0 ]
  has 'nothing to do' "$T/err"
  [ "$(nputs)" = 1 ]
  [ "$(order)" = "PUT /tasks/config?dry_run=1," ]

  printf 'export default 2' > "$SD/other.js"
  tasks diff "${A[@]}"
  [ "$rc" = 1 ]
  has '^~ script other.js$' "$T/out"

  printf 'export default 1' > "$SD/other.js"
  jq 'del(.tasks.other)' "$CFG" > "$W/c2.json"
  tasks diff --file "$W/c2.json" --scripts "$SD"
  [ "$rc" = 1 ]
  has '^- task other$' "$T/out"
  has '^- script other.js$' "$T/out"
}

@test "non-interactive push without --yes exits 2 and sends no config" {
  stored
  tasks push "${A[@]}"
  [ "$rc" = 2 ]
  has 'without --yes' "$T/err"
  [ "$(nputs)" = 1 ]
}

# --- secrets

@test "push --secrets stores secrets before the config, names only the names, and does not leak" {
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 0 ]
  has 'secrets stored: API_TOKEN, PING_URL' "$T/err"
  has 'stored: 2 tasks' "$T/err"
  case $(order) in
    "sops,PUT /tasks/config?dry_run=1,sops,PUT /tasks/secrets,PUT /tasks/config?dry_run=1,PUT /tasks/config,PUT /tasks/config?dry_run=1,"*) ;;
    *) fail "order: $(order)" ;;
  esac
  no_leak
  # curl got exactly the output of sops -d --output-type json FILE, on stdin
  grep -qx "sops -d --output-type json $SEC" "$ARGV"
  [ "$(cat "$FIX/secrets.cksum")" = "$(cksum < "$SOPSFIX/out.json")" ]
  grep -qx -e '@-' "$ARGV"
  # the server saw both values in full
  [ "$(cat "$FIX/secrets.lengths")" = "$(jq -c 'map_values(length)' "$SOPSFIX/out.json")" ]
}

@test "pushing again with --secrets re-sends the secrets but not the config; without it, a no-op" {
  tasks push "${A[@]}" --secrets "$SEC" --yes
  : > "$CALLS"
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 0 ]
  has 'secrets stored' "$T/err"
  [ "$(nputs)" = 1 ]
  tasks push "${A[@]}" --yes
  [ "$rc" = 0 ]
  has 'nothing to do' "$T/err"
  no_leak
}

@test "TASKS_SECRETS_FILE selects the sops file" {
  TASKS_SECRETS_FILE="$SEC" tasks push "${A[@]}" --yes
  has 'secrets stored' "$T/err"
}

@test "a bad decrypted shape exits 2 and sends nothing" {
  local shape
  for shape in '{"A":{"nested":"x"}}' '{"A":""}' '{"A":1}' '{"bad name":"x"}' '[]' '{}' 'not json'; do
    reset
    sops_out "$shape"
    tasks push "${A[@]}" --secrets "$SEC" --yes
    [ "$rc" = 2 ] || fail "shape $shape: rc=$rc"
    run ! has 'PUT /tasks' "$CALLS"
  done
}

@test "a missing sops file exits 2" {
  tasks push "${A[@]}" --secrets "$W/absent.yaml" --yes
  [ "$rc" = 2 ]
  run ! has 'PUT' "$CALLS"
}

@test "a nested value beside a good one is exit 2, without a leak" {
  sops_out "{\"API_TOKEN\":\"$CANARY\",\"N\":{\"x\":\"$CANARY\"}}"
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 2 ]
  run ! has 'PUT /tasks' "$CALLS"
  no_leak
}

# --- pull

@test "pull writes the config (sorted JSON) and the scripts byte-exact, and no secrets" {
  sops_out "{\"API_TOKEN\":\"$CANARY\"}"
  tasks push "${A[@]}" --secrets "$SEC" --yes
  P="$T/pulled"
  mkdir -p "$P"
  tasks pull --file "$P/tasks.json" --scripts "$P/scripts"
  [ "$rc" = 0 ]
  jq -S . "$CFG" | cmp -s - "$P/tasks.json"
  cmp -s "$SD/check-balance.js" "$P/scripts/check-balance.js"
  cmp -s "$SD/other.js" "$P/scripts/other.js"
  run ! grep -rl -e "$CANARY" "$P" "$T/out" "$T/err"
  [ "$(ls "$P")" = "scripts
tasks.json" ]
  # identical content again needs no --yes
  tasks pull --file "$P/tasks.json" --scripts "$P/scripts"
  [ "$rc" = 0 ]
}

@test "pull refuses to overwrite a differing file and names it; --yes overwrites" {
  tasks push "${A[@]}" --secrets "$SEC" --yes
  P="$T/pulled"
  tasks pull --file "$P/tasks.json" --scripts "$P/scripts"
  printf 'locally edited' > "$P/scripts/other.js"
  tasks pull --file "$P/tasks.json" --scripts "$P/scripts"
  [ "$rc" = 2 ]
  has "$P/scripts/other.js" "$T/err"
  [ "$(cat "$P/scripts/other.js")" = 'locally edited' ]
  tasks pull --file "$P/tasks.json" --scripts "$P/scripts" --yes
  [ "$rc" = 0 ]
  cmp -s "$SD/other.js" "$P/scripts/other.js"
}

@test "pull refuses a hostile script name (../x): exit 3, nothing written" {
  echo '{"config":{"tasks":{"t":{"script":"a.js","every":"1h"}}},"scripts":{"a.js":"ok","../x":"evil"},"secrets":[]}' > "$FIX/state.json"
  H="$T/hostile"
  mkdir -p "$H"
  tasks pull --file "$H/tasks.json" --scripts "$H/scripts"
  [ "$rc" = 3 ]
  [ ! -e "$T/x" ]
  [ ! -e "$H/tasks.json" ]
  [ ! -e "$H/scripts" ]
  [ ! -e "$H/x" ]
}

@test "pull refuses the script names .., ., a/b, one with a newline, and empty" {
  local evil
  H="$T/hostile"
  mkdir -p "$H"
  for evil in '..' '.' 'a/b' 'a
b' ''; do
    reset
    jq -n --arg n "$evil" '{config:{tasks:{}},scripts:{($n):"x"},secrets:[]}' > "$FIX/state.json"
    tasks pull --file "$H/tasks.json" --scripts "$H/scripts"
    [ "$rc" = 3 ] || fail "name '$evil': rc=$rc"
    [ ! -e "$H/tasks.json" ]
  done
}

@test "pull on a server without a config exits 3" {
  tasks pull --file "$T/h/tasks.json" --scripts "$T/h/scripts"
  [ "$rc" = 3 ]
  has 'no tasks config' "$T/err"
}

# --- first push of secrets (pending path)

@test "pending push on a terminal asks twice, shows the names and the diff, sends secrets between the prompts" {
  needs_python
  runtty 'y\ny\n' push "${A[@]}" --secrets "$SEC"
  [ "$rc" = 0 ]
  has 'Send secrets and apply?' "$T/err"
  has 'Apply?' "$T/err"
  has '^+ task balance$' "$T/out"
  has 'secrets not yet stored on node-control: API_TOKEN' "$T/err"
  case $(order) in
    "sops,PUT /tasks/config?dry_run=1,sops,PUT /tasks/secrets,PUT /tasks/config?dry_run=1,PUT /tasks/config,"*) ;;
    *) fail "order: $(order)" ;;
  esac
}

@test "declining the first question sends nothing" {
  needs_python
  runtty 'n\n' push "${A[@]}" --secrets "$SEC"
  [ "$rc" = 2 ]
  run ! has 'PUT /tasks/secrets' "$CALLS"
  run ! has 'PUT /tasks/config$' "$CALLS"
}

@test "declining the second question keeps the secrets but sends no config" {
  needs_python
  runtty 'y\nn\n' push "${A[@]}" --secrets "$SEC"
  [ "$rc" = 2 ]
  has 'PUT /tasks/secrets' "$CALLS"
  run ! has 'PUT /tasks/config$' "$CALLS"
}

@test "non-interactive pending push without --yes exits 2 before sending secrets" {
  tasks push "${A[@]}" --secrets "$SEC"
  [ "$rc" = 2 ]
  has 'without --yes' "$T/err"
  run ! has 'PUT /tasks/secrets' "$CALLS"
  run ! has 'PUT /tasks/config$' "$CALLS"
}

@test "a non-secret problem beside a missing secret: exit 2, nothing sent" {
  jq '.tasks.balance.bogus = true' "$CFG" > "$W/bogus.json"
  force PUT_tasks_config 422 '{"error":"invalid task config","problems":["task balance: bogus: unknown field","task balance: secret API_TOKEN is not stored (push secrets first)"]}'
  tasks push --file "$W/bogus.json" --scripts "$SD" --secrets "$SEC" --yes
  [ "$rc" = 2 ]
  has 'unknown field' "$T/err"
  run ! has 'PUT /tasks/secrets' "$CALLS"
}

@test "a missing secret that is not in the sops file: exit 2, nothing sent" {
  sops_out '{"OTHER":"v"}'
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 2 ]
  has 'API_TOKEN' "$T/err"
  has 'not in' "$T/err"
  run ! has 'PUT /tasks/secrets' "$CALLS"
}

@test "every curl call starts with -q (no ~/.curlrc)" {
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ -s "$FIRSTARG" ]
  [ "$(sort -u "$FIRSTARG")" = "-q" ]
  [ "$(grep -c . "$FIRSTARG")" = "$(grep -c '^PUT\|^GET' "$CALLS")" ]
}

# --- answers to the secrets request

@test "secrets 422: dedicated message, exit 2, no config sent" {
  force PUT_tasks_secrets 422 '{"error":"a secret name is invalid"}'
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 2 ]
  has 'secrets were not stored (HTTP 422): a secret name is invalid' "$T/err"
  run ! has 'refused the config' "$T/err"
  run ! has 'PUT /tasks/config$' "$CALLS"
}

@test "secrets 500: exit 3" {
  force PUT_tasks_secrets 500 '{}'
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 3 ]
  has 'secrets were not stored' "$T/err"
}

@test "secrets transport failure: no claim either way, exit 3, no config sent" {
  : > "$FIX/force.PUT_tasks_secrets.transport"
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 3 ]
  has 'could not confirm that the secrets were stored; rerun push' "$T/err"
  run ! has 'were not stored' "$T/err"
  run ! has 'PUT /tasks/config$' "$CALLS"
}

@test "pending_write on the secrets answer is surfaced" {
  force PUT_tasks_secrets 200 '{"stored":["API_TOKEN"],"pending_write":true}'
  tasks push "${A[@]}" --secrets "$SEC" --yes
  has 'has not yet written the secrets' "$T/err"
}

@test "sops failing while sending: exit 2, no config sent" {
  : > "$FIX/sops.fail.2"
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 2 ]
  has 'sops failed while' "$T/err"
  run ! has 'PUT /tasks/config$' "$CALLS"
  no_leak
}

@test "sops failing at validation: exit 2, nothing sent" {
  : > "$FIX/sops.fail.1"
  tasks push "${A[@]}" --secrets "$SEC" --yes
  [ "$rc" = 2 ]
  has 'could not decrypt' "$T/err"
  [ ! -s "$CALLS" ] || [ "$(order)" = "sops," ]
  no_leak
}

# --- flags with no effect

@test "--secrets on check, diff or pull, and --yes on check or diff, exit 2 without a request" {
  local f
  for f in "check --secrets $SEC" "diff --secrets $SEC" "pull --secrets $SEC" "check --yes" "diff --yes"; do
    reset
    # shellcheck disable=SC2086 # split the subcommand and its flag
    tasks $f "${A[@]}"
    [ "$rc" = 2 ] || fail "'$f': rc=$rc"
    [ ! -s "$CALLS" ]
  done
}

@test "TASKS_SECRETS_FILE stays silently ignored by check" {
  stored
  TASKS_SECRETS_FILE="$SEC" tasks check "${A[@]}"
  [ "$rc" = 0 ]
}

# --- remote failures

@test "403 exits 3" {
  force PUT_tasks_config 403 '{"error":"forbidden"}'
  tasks check "${A[@]}"
  [ "$rc" = 3 ]
}

@test "503 exits 3" {
  force GET_tasks_config 503 '{"error":"degraded"}'
  tasks pull --file "$T/p/tasks.json" --scripts "$T/p/scripts"
  [ "$rc" = 3 ]
}

@test "an unreachable server exits 3" {
  : > "$FIX/unreachable"
  tasks diff "${A[@]}"
  [ "$rc" = 3 ]
}

@test "post-push mismatch exits 3" {
  stored
  : > "$FIX/noapply"
  tasks push "${A[@]}" --yes
  [ "$rc" = 3 ]
  has 'live config differs after push' "$T/err"
}

# --- usage

@test "an unknown subcommand, no subcommand or an unknown option exits 2" {
  tasks frobnicate
  [ "$rc" = 2 ]
  tasks
  [ "$rc" = 2 ]
  tasks check --bogus
  [ "$rc" = 2 ]
}

@test "a missing or option-like NODE_CONTROL_URL exits 2" {
  run -2 env -u NODE_CONTROL_URL sh "$script" check "${A[@]}"
  NODE_CONTROL_URL=--evil run -2 sh "$script" check "${A[@]}"
}

@test "TASKS_FILE and TASKS_SCRIPTS_DIR are honoured" {
  stored
  cd "$T"
  TASKS_FILE="$CFG" TASKS_SCRIPTS_DIR="$SD" tasks diff
  [ "$rc" = 1 ] || fail "rc=$rc: $(cat "$T/err")"
  has '^+ script check-balance.js$' "$T/out"
}
