#!/usr/bin/env bats
# Tests for scripts/headscale-policy.sh. No network: curl and flyctl are the fakes in headscale-policy/bin; jq and git
# are real. Ported from scripts/test/headscale-policy/run.sh (ADR 0004).

bats_require_minimum_version 1.5.0

POL='{"acls":[{"action":"accept","src":["alice"],"dst":["*:*"]}]}'
OK_PREVIEW='{"valid":true,"error":"","diff":"--- live\n+++ new\n+x\n","warnings":[]}'

setup() {
  load ../helpers
  command -v jq > /dev/null 2>&1 || skip "jq is not installed"
  script="$REPO/scripts/headscale-policy.sh"
  T="$BATS_TEST_TMPDIR"
  export FIX="$T/fix" CALLS="$T/calls" FLY_ARGS="$T/flyctl.args" FLY_CALLS="$T/flycalls" RETRY_SLEEP=0
  export PATH="$REPO/test/scripts/headscale-policy/bin:$PATH" NODE_CONTROL_URL="http://nc.example.test/"
  unset POLICY_FILE HS_APP
  mkdir -p "$FIX"
  : > "$CALLS"
  FILE="$T/acl.json"
  printf '%s' "$POL" > "$FILE"
}

# fx KEY STATUS BODY [N]: the fake curl's answer to KEY (to its Nth call when N is given)
fx() {
  local base="$FIX/$1${4:+.$4}"
  printf '%s' "$2" > "$base.status"
  printf '%s' "$3" > "$base.body"
}
# fxfail KEY [N]: KEY (its Nth call) fails to connect
fxfail() { : > "$FIX/$1${2:+.$2}.fail"; }
# reset: forget every fixture and recorded call, for a second run in the same test
reset() {
  rm -rf "$FIX" "$FLY_ARGS" "$FLY_ARGS.stdin" "$FLY_ARGS.get" "$FLY_CALLS"
  mkdir -p "$FIX"
  : > "$CALLS"
}
# pol ARGS: runs the client, stdout in $T/out, stderr in $T/err, exit status in $rc
pol() {
  rc=0
  sh "$script" "$@" > "$T/out" 2> "$T/err" || rc=$?
}
ncalls() { wc -l < "$CALLS" | tr -d ' '; }
order() { tr '\n' ',' < "$CALLS"; }
has() { grep -q -e "$1" "$2"; }
hasnt() { ! grep -q -e "$1" "$2"; }
state_json() { jq -n --arg p "$1" --arg u "2026-10-24T10:00:00Z" '{policy:$p,updated_at:$u,pending:null,history:[]}'; }
# apply_ok: fixtures for a full successful apply (the state is read twice: the base, then the verification)
apply_ok() {
  reset
  fx POST_policy_preview 200 "$OK_PREVIEW"
  fx GET_policy_state 200 "$(state_json '{"acls":[]}')" 1
  fx GET_policy_state 200 "$(state_json "$POL")" 2
  fx POST_policy_apply 200 '{"change_id":7,"deadline":"2026-10-24T10:02:00Z"}'
  fx POST_policy_confirm 204 ''
}
# git_repo: a repo in $G with sub/acl.json committed as $POL
git_repo() {
  G="$T/repo"
  mkdir -p "$G/sub"
  git -C "$G" init -q
  printf '%s' "$POL" > "$G/sub/acl.json"
  git -C "$G" add sub/acl.json
  git -C "$G" -c user.name=t -c user.email=t@example.test -c commit.gpgsign=false commit -q -m init
}
flycalls() { wc -l < "$FLY_CALLS" | tr -d ' '; }

# --- check

@test "check: a valid policy exits 0 after one preview, with the file sent as {policy}" {
  fx POST_policy_preview 200 "$OK_PREVIEW"
  pol check --file "$FILE"
  [ "$rc" = 0 ]
  # the trailing slash of NODE_CONTROL_URL is stripped
  [ "$(order)" = "POST /policy/preview," ]
  jq -e --arg p "$POL" '.policy == $p' "$FIX/lastbody.POST_policy_preview"
}

@test "check: prints the server's warnings" {
  fx POST_policy_preview 200 '{"valid":true,"error":"","diff":"","warnings":["no acls","tag:x unknown"]}'
  pol check --file "$FILE"
  [ "$rc" = 0 ]
  has 'warning: no acls' "$T/err"
  has 'warning: tag:x unknown' "$T/err"
}

@test "check: an invalid policy exits 2 with the server error" {
  fx POST_policy_preview 200 '{"valid":false,"error":"bad rule at line 3","diff":"","warnings":[]}'
  pol check --file "$FILE"
  [ "$rc" = 2 ]
  has 'bad rule at line 3' "$T/err"
  [ "$(order)" = "POST /policy/preview," ]
}

# --- diff

@test "diff: an equal policy exits 0 with no output" {
  fx GET_policy_state 200 "$(state_json "$POL")"
  pol diff --file "$FILE"
  [ "$rc" = 0 ]
  [ ! -s "$T/out" ]
}

@test "diff: ignores formatting and key order" {
  fx GET_policy_state 200 "$(state_json '{
  "acls": [ {"src": ["alice"], "dst": ["*:*"], "action": "accept"} ]
}')"
  pol diff --file "$FILE"
  [ "$rc" = 0 ]
}

@test "diff: a different policy exits 1 with a unified diff on stdout" {
  fx GET_policy_state 200 "$(state_json '{"acls":[]}')"
  pol diff --file "$FILE"
  [ "$rc" = 1 ]
  has '^--- live' "$T/out"
  has '^+++ file' "$T/out"
  has 'alice' "$T/out"
}

@test "diff: compares raw text when the policy is not JSON" {
  printf 'plain text\n' > "$T/plain"
  fx GET_policy_state 200 "$(state_json 'plain text
')"
  pol diff --file "$T/plain"
  [ "$rc" = 0 ]
}

# --- apply: git and confirmation guards

@test "apply: a file with uncommitted changes exits 2 without network, also by a relative path" {
  git_repo
  printf '%s' '{"acls":[]}' > "$G/sub/acl.json"
  pol apply --yes --file "$G/sub/acl.json"
  [ "$rc" = 2 ]
  [ "$(ncalls)" = 0 ]
  has 'uncommitted' "$T/err"
  reset
  rc=0
  (cd "$G" && sh "$script" apply --yes --file sub/acl.json > "$T/out" 2> "$T/err") || rc=$?
  [ "$rc" = 2 ]
  [ "$(ncalls)" = 0 ]
}

@test "apply: --allow-dirty skips the git guard" {
  git_repo
  printf '%s' '{"acls":[]}' > "$G/sub/acl.json"
  apply_ok
  fx GET_policy_state 200 "$(state_json '{"acls":[]}')" 2
  pol apply --yes --allow-dirty --file "$G/sub/acl.json"
  [ "$rc" = 0 ]
}

@test "apply: a committed file by a relative path proceeds" {
  git_repo
  apply_ok
  rc=0
  (cd "$G" && sh "$script" apply --yes --file sub/acl.json > "$T/out" 2> "$T/err") || rc=$?
  [ "$rc" = 0 ]
}

@test "apply: without --yes and without a terminal exits 2 before applying" {
  fx POST_policy_preview 200 "$OK_PREVIEW"
  fx GET_policy_state 200 "$(state_json '{}')"
  pol apply --file "$FILE" < /dev/null
  [ "$rc" = 2 ]
  has 'refusing to apply without --yes' "$T/err"
  hasnt 'POST /policy/apply' "$CALLS"
}

# --- apply: the happy path

@test "apply: state, preview, apply, state, confirm, with the right bodies" {
  apply_ok
  pol apply --yes --file "$FILE"
  [ "$rc" = 0 ]
  [ "$(order)" = "GET /policy/state,POST /policy/preview,POST /policy/apply,GET /policy/state,POST /policy/confirm," ]
  jq -e --arg p "$POL" '.policy == $p and .base_updated_at == "2026-10-24T10:00:00Z"' "$FIX/lastbody.POST_policy_apply"
  # the confirm carries the change id of the apply
  jq -e '. == {change_id: 7}' "$FIX/lastbody.POST_policy_confirm"
  # the preview diff is printed
  has '+x' "$T/out"
}

@test "apply: accepts a reformatted but equal live policy" {
  apply_ok
  fx GET_policy_state 200 "$(state_json '{
  "acls": [ {"src": ["alice"], "dst": ["*:*"], "action": "accept"} ]
}')" 2
  pol apply --yes --file "$FILE"
  [ "$rc" = 0 ]
}

# --- apply: error paths

@test "apply: a different live policy after the apply exits 4 without confirming" {
  apply_ok
  fx GET_policy_state 200 "$(state_json '{"acls":[]}')" 2
  pol apply --yes --file "$FILE"
  [ "$rc" = 4 ]
  hasnt 'confirm' "$CALLS"
  has 'live policy is not the one that was applied' "$T/err"
}

@test "apply: 202 uncertain with a different live policy exits 4 without confirming" {
  apply_ok
  fx POST_policy_apply 202 '{"change_id":3,"uncertain":true,"detail":"outcome unknown; an automatic revert is armed"}'
  fx GET_policy_state 200 "$(state_json '{"acls":[]}')" 2
  pol apply --yes --file "$FILE"
  [ "$rc" = 4 ]
  hasnt 'confirm' "$CALLS"
  has 'warning:' "$T/err"
}

@test "apply: 202 uncertain warns, continues, and confirms the id from the 202 answer" {
  apply_ok
  fx POST_policy_apply 202 '{"change_id":3,"uncertain":true,"detail":"outcome unknown; an automatic revert is armed"}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 0 ]
  has 'warning:' "$T/err"
  has 'confirm' "$CALLS"
  jq -e '. == {change_id: 3}' "$FIX/lastbody.POST_policy_confirm"
}

@test "apply: a 409 from confirm exits 4" {
  apply_ok
  fx POST_policy_confirm 409 '{"detail":"no change is pending"}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 4 ]
  has 'not confirmed' "$T/err"
}

@test "apply: a 409 from apply (the state moved after the read) exits 2 without confirming" {
  apply_ok
  fx POST_policy_apply 409 '{"detail":"the policy changed since you loaded it"}'
  fx GET_policy_state 200 "$(state_json '{}')" 1
  pol apply --yes --file "$FILE"
  [ "$rc" = 2 ]
  hasnt 'confirm' "$CALLS"
  has 'another change is pending' "$T/err"
}

@test "apply: 422 and 413 exit 2 and print the detail" {
  apply_ok
  fx POST_policy_apply 422 '{"detail":"headscale says no: bad tag"}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 2 ]
  has 'headscale says no: bad tag' "$T/err"
  hasnt 'confirm' "$CALLS"
  apply_ok
  fx POST_policy_apply 413 '{"detail":"the policy is too large"}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 2 ]
  has 'too large' "$T/err"
}

@test "apply: a 500, or an answer without change_id, exits 3 without confirming" {
  apply_ok
  fx POST_policy_apply 500 '{}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 3 ]
  apply_ok
  fx POST_policy_apply 200 '{"deadline":"x"}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 3 ]
  hasnt 'confirm' "$CALLS"
}

@test "apply: lost access after the change: 3 verification retries, no confirm, exit 4" {
  apply_ok
  rm -f "$FIX/GET_policy_state.2."*
  fxfail GET_policy_state 2
  fxfail GET_policy_state 3
  fxfail GET_policy_state 4
  pol apply --yes --file "$FILE"
  [ "$rc" = 4 ]
  hasnt 'confirm' "$CALLS"
  has 'reverts automatically' "$T/err"
  [ "$(grep -c 'GET /policy/state' "$CALLS")" = 4 ]
}

@test "apply: a failing confirm exits 3 and says the change will revert" {
  apply_ok
  fx POST_policy_confirm 500 '{}'
  pol apply --yes --file "$FILE"
  [ "$rc" = 3 ]
  has 'revert' "$T/err"
}

# --- pull

@test "pull: writes the exact bytes and leaves no temp file" {
  fx GET_policy_state 200 "$(state_json '{"acls":[]}
')"
  printf 'old' > "$T/pulled.json"
  pol pull --file "$T/pulled.json"
  [ "$rc" = 0 ]
  [ "$(cat "$T/pulled.json"; echo x)" = '{"acls":[]}
x' ]
  [ -z "$(find "$T" -mindepth 1 -maxdepth 1 -name '*.pulled.json*')" ]
}

@test "pull: keeps the mode of an existing file and creates a new one with 0644" {
  fx GET_policy_state 200 "$(state_json '{"acls":[]}')"
  printf 'old' > "$T/mode.json"
  chmod 640 "$T/mode.json"
  pol pull --file "$T/mode.json"
  [ "$(ls -l "$T/mode.json" | cut -c1-10)" = "-rw-r-----" ]
  pol pull --file "$T/new.json"
  [ "$(ls -l "$T/new.json" | cut -c1-10)" = "-rw-r--r--" ]
}

@test "pull: keeps the old file on a transport failure or an HTTP 500" {
  printf 'old' > "$T/pulled.json"
  fxfail GET_policy_state
  pol pull --file "$T/pulled.json"
  [ "$rc" = 3 ]
  [ "$(cat "$T/pulled.json")" = old ]
  reset
  fx GET_policy_state 500 '{}'
  pol pull --file "$T/pulled.json"
  [ "$rc" = 3 ]
  [ "$(cat "$T/pulled.json")" = old ]
}

# --- bootstrap

@test "bootstrap: without HS_APP or without --yes exits 2 and runs no flyctl" {
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 2 ]
  HS_APP=hs-app pol bootstrap --file "$FILE"
  [ "$rc" = 2 ]
  [ ! -e "$FLY_ARGS" ]
}

@test "bootstrap: one set over stdin and one direct get, no remote shell, no node-control" {
  export HS_APP=hs-app
  cp "$FILE" "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 0 ]
  has "switch the server to policy.mode: database" "$T/err"
  # flyctl ssh console for the app
  has 'ssh' "$FLY_ARGS"
  has 'hs-app' "$FLY_ARGS"
  # set: one exec of the headscale binary, policy on stdin, direct database access, forced
  has '--pty=false' "$FLY_ARGS"
  has '-c /etc/headscale/config.yaml policy set -f /dev/stdin --bypass-grpc-and-access-database-directly --force' "$FLY_ARGS"
  cmp -s "$FILE" "$FLY_ARGS.stdin"
  # get: reads the stored policy back directly
  has 'hs-app' "$FLY_ARGS.get"
  has 'policy get --bypass-grpc-and-access-database-directly --force' "$FLY_ARGS.get"
  run ! grep -q 'sh -c\|base64\|/tmp/' "$FLY_ARGS" "$FLY_ARGS.get"
  [ "$(ncalls)" = 0 ]
  [ "$(flycalls)" = 2 ]
}

@test "bootstrap: accepts a reformatted, equal read-back" {
  export HS_APP=hs-app
  printf '%s' '{ "acls": [ {"src":["alice"],"dst":["*:*"],"action":"accept"} ] }' > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 0 ]
}

@test "bootstrap: a different, empty or empty-output read-back exits 3" {
  export HS_APP=hs-app
  printf '%s' '{ "acls": [] }' > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 3 ]
  has 'was NOT loaded' "$T/err"
  reset
  : > "$FIX/flyctl.empty"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 3 ]
  has 'was NOT loaded' "$T/err"
  reset
  : > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 3 ]
}

@test "bootstrap: a failing read-back exits 3, after the set" {
  export HS_APP=hs-app
  printf '%s' "$POL" > "$FIX/flyctl.get.out"
  : > "$FIX/flyctl.failget"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 3 ]
  has 'reading the policy back' "$T/err"
  [ "$(flycalls)" = 2 ]
}

@test "bootstrap: a failing flyctl exits 3" {
  export HS_APP=hs-app
  : > "$FIX/flyctl.fail"
  pol bootstrap --yes --file "$FILE"
  [ "$rc" = 3 ]
  has 'was NOT loaded' "$T/err"
}

# HuJSON file (comments, trailing commas) against what headscale stores (comments blanked)
hujson() {
  HU="$T/hu.json"
  printf '%s\n' '{ // note' '  "acls": [ {"action":"accept","src":["alice"],"dst":["*:*"],},' '  ],' '}' > "$HU"
}

@test "bootstrap: a commented file stored without comments exits 0 with a warning" {
  export HS_APP=hs-app
  hujson
  printf '%s' '{
  "acls": [ {"action":"accept","src":["alice"],"dst":["*:*"]} ]
}' > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$HU"
  [ "$rc" = 0 ]
  has 'warning: the policy file contains comments or trailing commas' "$T/err"
}

@test "bootstrap: a read-back with a blanked comment and kept trailing commas exits 0 with a warning" {
  export HS_APP=hs-app
  hujson
  printf '%s\n' '{        ' '  "acls": [ {"action":"accept","src":["alice"],"dst":["*:*"],},' '  ],' '}' > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$HU"
  [ "$rc" = 0 ]
  has 'warning: the policy file contains comments' "$T/err"
}

@test "bootstrap: a commented file against a broken, empty, non-JSON, {} or non-object read-back exits 3" {
  export HS_APP=hs-app
  hujson
  printf '%s\n' '{        ' '  "acls": [ ' '}' > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$HU"
  [ "$rc" = 3 ]
  : > "$FIX/flyctl.get.out"
  pol bootstrap --yes --file "$HU"
  [ "$rc" = 3 ]
  has 'NOT loaded' "$T/err"
  for back in 'not json at all' '{}' '[1,2]'; do
    printf '%s' "$back" > "$FIX/flyctl.get.out"
    pol bootstrap --yes --file "$HU"
    [ "$rc" = 3 ]
  done
}

@test "bootstrap: refuses a file over 64 KiB and an option-like app name" {
  export HS_APP=hs-app
  head -c 70000 /dev/zero | tr '\0' 'a' > "$T/big.json"
  pol bootstrap --yes --file "$T/big.json"
  [ "$rc" = 2 ]
  [ ! -e "$FLY_ARGS" ]
  HS_APP=-oProxyCommand=x pol bootstrap --yes --file "$FILE"
  [ "$rc" = 2 ]
}

# --- usage and transport errors

@test "usage errors exit 2" {
  pol frobnicate
  [ "$rc" = 2 ]
  pol
  [ "$rc" = 2 ]
  NODE_CONTROL_URL='' pol check --file "$FILE"
  [ "$rc" = 2 ]
  NODE_CONTROL_URL=--evil pol check --file "$FILE"
  [ "$rc" = 2 ]
  pol check --file "$T/missing.json"
  [ "$rc" = 2 ]
  pol check --bogus
  [ "$rc" = 2 ]
}

@test "transport failures and HTTP errors exit 3" {
  fxfail POST_policy_preview
  pol check --file "$FILE"
  [ "$rc" = 3 ]
  reset
  fx POST_policy_preview 403 ''
  pol check --file "$FILE"
  [ "$rc" = 3 ]
  reset
  fx GET_policy_state 503 ''
  pol diff --file "$FILE"
  [ "$rc" = 3 ]
}
