#!/usr/bin/env bats
# Tests for scripts/headscale-tag-node.sh. No network: curl is the fake in headscale-tag-node/bin (a tiny stateful
# headscale); jq is real. Ported from scripts/test/headscale-tag-node/run.sh (ADR 0004).

bats_require_minimum_version 1.5.0

NODES='[
 {"id":"1","name":"host-a","givenName":"runner-1","forcedTags":["tag:exit","tag:aaa"],"validTags":["tag:self"],"invalidTags":["tag:nope"],"tags":[]},
 {"id":"2","name":"host-b","givenName":"twin","forcedTags":[],"validTags":[]},
 {"id":"3","name":"host-c","givenName":"twin","forcedTags":[],"validTags":[]},
 {"id":"4","name":"runner-2","givenName":"runner-2-x","forcedTags":["tag:task-runner"],"validTags":[]}
]'
UNODES='[
 {"id":"11","name":"h1","givenName":"u-tagged","tags":["tag:exit","tag:aaa"]},
 {"id":"12","name":"h2","givenName":"u-owned","tags":[]},
 {"id":"13","name":"h3","givenName":"u-one","tags":["tag:task-runner"]},
 {"id":"14","name":"h4","givenName":"odd"}
]'

setup() {
  load ../helpers
  command -v jq > /dev/null 2>&1 || skip "jq is not installed"
  script="$REPO/scripts/headscale-tag-node.sh"
  T="$BATS_TEST_TMPDIR"
  SCRATCH="$T/tmp"
  # where HEADSCALE_API_KEY_CMD reads its key: outside every scanned place
  KEYDIR="$T/keys"
  mkdir -p "$SCRATCH" "$KEYDIR"
  export FIX="$T/fix" CALLS="$T/calls" ARGV="$T/argv" LEAK="$T/leak" FIRSTARG="$T/firstarg"
  export CANARY='hskey-api-canary-s3cr3t' CANARY2='hskey-api-canary-fr0m-cmd'
  printf '%s' "$CANARY2" > "$KEYDIR/key"
  export TMPDIR="$SCRATCH" PATH="$REPO/test/scripts/headscale-tag-node/bin:$PATH"
  export HEADSCALE_URL="https://headscale.example.com/" HEADSCALE_API_KEY="$CANARY" EXPECT_KEY="$CANARY"
  unset HEADSCALE_API_KEY_CMD REQ_MAX_TIME
  reset
}

# reset [NODES]: a fresh fake headscale with the legacy nodes (or NODES), and empty logs
reset() {
  rm -rf "$FIX"
  mkdir -p "$FIX"
  printf '%s' "${1:-$NODES}" > "$FIX/nodes.json"
  : > "$CALLS"
  : > "$ARGV"
  : > "$LEAK"
  : > "$FIRSTARG"
}
ureset() { reset "$UNODES"; }
# tag ARGS: runs the helper, stdout in $T/out, stderr in $T/err, exit status in $rc
tag() {
  rc=0
  sh "$script" "$@" > "$T/out" 2> "$T/err" || rc=$?
}
# tagenv VAR=value... -- ARGS: like tag with a changed environment
tagenv() {
  rc=0
  (
    while [ "$1" != -- ]; do
      # shellcheck disable=SC2163 # export "VAR=value" is intended
      export "$1"
      shift
    done
    shift
    exec sh "$script" "$@"
  ) > "$T/out" 2> "$T/err" || rc=$?
}
forced() { jq -c --arg id "$1" '.[] | select((.id | tostring) == $id) | .forcedTags' "$FIX/nodes.json"; }
utags() { jq -c --arg id "$1" '.[] | select((.id | tostring) == $id) | .tags' "$FIX/nodes.json"; }
posts() { grep -c '^POST' "$CALLS" | tr -d ' '; }
body() { jq -c . "$FIX/lastbody"; }
# no_leak: the keys are not in stdout, stderr, any curl argv, the call log or a temp file
no_leak() {
  local f
  for f in "$T/out" "$T/err" "$ARGV" "$CALLS"; do
    run ! grep -q -e "$CANARY" -e "$CANARY2" "$f"
  done
  [ ! -s "$LEAK" ]
  run ! grep -rq -e "$CANARY" -e "$CANARY2" "$SCRATCH"
}

# --- show

@test "show: only reads, prints the id, the legacy model and the forced/valid/other split" {
  tag show --node runner-1
  [ "$rc" = 0 ]
  [ "$(cat "$CALLS")" = "GET /api/v1/node" ]
  grep -qx "node: runner-1 (id 1)" "$T/out"
  grep -q "^model: legacy" "$T/out"
  grep -qx "forced (admin-set): \[tag:aaa tag:exit\]" "$T/out"
  grep -q "^valid .*: \[tag:self\]$" "$T/out"
  grep -qx "other: \[\]" "$T/out"
  # invalid tags are ignored
  run ! grep -q "tag:nope" "$T/out"
  no_leak
}

@test "show: matches the given name, never the host name" {
  tag show --node host-a
  [ "$rc" = 2 ]
}

@test "show: snake_case field names are read too" {
  : > "$FIX/snake"
  tag show --node runner-1
  [ "$rc" = 0 ]
  grep -qx "forced (admin-set): \[tag:aaa tag:exit\]" "$T/out"
  grep -q "^valid .*: \[tag:self\]$" "$T/out"
}

# --- add

@test "add without --yes: prints the plan, exits 1, leaves the node alone" {
  tag add --node runner-1 --tag tag:task-runner
  [ "$rc" = 1 ]
  [ "$(posts)" = 0 ]
  grep -qx "forced: \[tag:aaa tag:exit\] -> \[tag:aaa tag:exit tag:task-runner\]" "$T/out"
  grep -q "REPLACES" "$T/out"
  [ "$(forced 1)" = '["tag:exit","tag:aaa"]' ]
}

@test "add --yes: sends the sorted union, re-reads the node, never leaks the key" {
  tag add --node runner-1 --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  grep -q "^applied" "$T/out"
  # keeps the other forced tags; valid tags are never sent as forced
  [ "$(body)" = '{"tags":["tag:aaa","tag:exit","tag:task-runner"]}' ]
  run ! grep -q "tag:self" "$FIX/lastbody"
  # the trailing slash of the URL is stripped
  grep -qx "POST /api/v1/node/1/tags" "$CALLS"
  run ! grep -q "//api" "$CALLS"
  [ "$(tr '\n' , < "$CALLS")" = "GET /api/v1/node,POST /api/v1/node/1/tags,GET /api/v1/node," ]
  no_leak
  # every curl call starts with -q, and curl reads its config (the key) from stdin
  [ -s "$FIRSTARG" ]
  [ "$(sort -u "$FIRSTARG")" = "-q" ]
  grep -qx -- "-K" "$ARGV"
}

@test "add is idempotent: no POST when the tag is already forced" {
  tag add --node runner-2-x --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  [ "$(posts)" = 0 ]
  grep -q "(no change)" "$T/out"
}

# --- remove

@test "remove keeps the rest" {
  tag remove --node runner-1 --tag tag:exit --yes
  [ "$rc" = 0 ]
  [ "$(body)" = '{"tags":["tag:aaa"]}' ]
  [ "$(forced 1)" = '["tag:aaa"]' ]
}

@test "remove of an absent tag changes nothing" {
  tag remove --node runner-1 --tag tag:absent --yes
  [ "$rc" = 0 ]
  [ "$(posts)" = 0 ]
}

@test "remove of a requested-only tag notes that it stays" {
  tag remove --node runner-1 --tag tag:self --yes
  [ "$rc" = 0 ]
  [ "$(posts)" = 0 ]
  grep -q "requests itself" "$T/err"
}

@test "remove without --yes: exit 1, no POST" {
  tag remove --node runner-1 --tag tag:aaa
  [ "$rc" = 1 ]
  [ "$(posts)" = 0 ]
}

# --- validation (exit 2)

@test "an ambiguous given name or a missing node exits 2 without a POST" {
  tag add --node twin --tag tag:task-runner --yes
  [ "$rc" = 2 ]
  [ "$(posts)" = 0 ]
  grep -q "2 nodes" "$T/err"
  reset
  tag add --node nobody --tag tag:task-runner --yes
  [ "$rc" = 2 ]
  [ "$(posts)" = 0 ]
}

@test "a bad tag exits 2 before any request" {
  local t
  for t in 'Tag:x' 'tag:' 'tag:-x' 'tag:a_b' 'task-runner' "tag:$(printf 'a%.0s' $(seq 1 64))" 'tag:x
tag:y'; do
    reset
    tag add --node runner-1 --tag "$t" --yes
    [ "$rc" = 2 ]
    [ ! -s "$CALLS" ]
  done
}

@test "usage errors exit 2" {
  tag show --node runner-1 --tag tag:x
  [ "$rc" = 2 ]
  tag add --node runner-1
  [ "$rc" = 2 ]
  tag frob --node runner-1
  [ "$rc" = 2 ]
  tag show --node runner-1 --allow-ownership-change
  [ "$rc" = 2 ]
}

@test "a missing or option-like HEADSCALE_URL exits 2" {
  tagenv HEADSCALE_URL=-x -- show --node runner-1
  [ "$rc" = 2 ]
  [ ! -s "$CALLS" ]
  tagenv HEADSCALE_URL= -- show --node runner-1
  [ "$rc" = 2 ]
}

@test "a missing key, or a key with a quote, exits 2 before any request and is not shown" {
  tagenv HEADSCALE_API_KEY= -- show --node runner-1
  [ "$rc" = 2 ]
  [ ! -s "$CALLS" ]
  tagenv 'HEADSCALE_API_KEY=bad"key' -- show --node runner-1
  [ "$rc" = 2 ]
  run ! grep -q "bad" "$T/err"
  [ ! -s "$CALLS" ]
}

# --- HEADSCALE_API_KEY_CMD

@test "HEADSCALE_API_KEY_CMD supplies the key, wins over HEADSCALE_API_KEY, and does not leak" {
  tagenv EXPECT_KEY="$CANARY2" HEADSCALE_API_KEY=wrong-key HEADSCALE_API_KEY_CMD="cat '$KEYDIR/key'" -- add --node runner-1 --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  [ "$(forced 1)" = '["tag:aaa","tag:exit","tag:task-runner"]' ]
  no_leak
}

@test "a failing HEADSCALE_API_KEY_CMD exits 2 without echoing its output" {
  tagenv HEADSCALE_API_KEY_CMD="echo $CANARY2; exit 1" -- show --node runner-1
  [ "$rc" = 2 ]
  run ! grep -q "$CANARY2" "$T/out" "$T/err"
  [ ! -s "$CALLS" ]
}

# --- remote failures (exit 3)

@test "a failed verification exits 3" {
  : > "$FIX/noop"
  tag add --node runner-1 --tag tag:task-runner --yes
  [ "$rc" = 3 ]
  [ "$(posts)" = 1 ]
  grep -q "not \[tag:aaa tag:exit tag:task-runner\]" "$T/err"
}

@test "a 403, a rejected key (401) or an unreachable headscale exits 3, without leaking the key" {
  printf 403 > "$FIX/status"
  tag add --node runner-1 --tag tag:task-runner --yes
  [ "$rc" = 3 ]
  grep -q "HTTP 403" "$T/err"
  reset
  tagenv EXPECT_KEY=other -- show --node runner-1
  [ "$rc" = 3 ]
  grep -q "HTTP 401" "$T/err"
  no_leak
  reset
  : > "$FIX/unreachable"
  tag show --node runner-1
  [ "$rc" = 3 ]
}

# --- legacy extras

@test "legacy snake_case: add --yes keeps the forced tags and verifies" {
  : > "$FIX/snake"
  tag add --node runner-1 --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  [ "$(forced 1)" = '["tag:aaa","tag:exit","tag:task-runner"]' ]
}

@test "legacy: adding a requested-only tag notes it becomes admin-held" {
  tag add --node runner-1 --tag tag:self
  [ "$rc" = 1 ]
  grep -q "admin-held" "$T/err"
}

@test "a numeric id works (route and read-back)" {
  reset '[{"id":7,"name":"h","givenName":"num","forcedTags":["tag:a"],"validTags":[]}]'
  tag add --node num --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  grep -qx "POST /api/v1/node/7/tags" "$CALLS"
  [ "$(forced 7)" = '["tag:a","tag:task-runner"]' ]
}

@test "legacy mode is exempt from the ownership guard: first and last forced tag need only --yes" {
  reset '[{"id":"21","givenName":"l-empty","forcedTags":[],"validTags":[]},{"id":"22","givenName":"l-one","forcedTags":["tag:x"],"validTags":[]}]'
  tag add --node l-empty --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  [ "$(posts)" = 1 ]
  [ "$(forced 21)" = '["tag:task-runner"]' ]
  : > "$CALLS"
  tag remove --node l-one --tag tag:x --yes
  [ "$rc" = 0 ]
  [ "$(posts)" = 1 ]
  [ "$(forced 22)" = '[]' ]
}

@test "a forced field with tags outside forced/valid is ambiguous: add, remove and show exit 2, no POST" {
  local c
  for c in "add --tag tag:task-runner --yes" "remove --tag tag:t --yes" "show"; do
    reset '[{"id":"31","givenName":"amb","forcedTags":[],"tags":["tag:t"]}]'
    # shellcheck disable=SC2086 # word splitting of $c is intended
    tag $c --node amb
    [ "$rc" = 2 ]
    [ "$(posts)" = 0 ]
    grep -q "ambiguous node shape" "$T/err"
  done
}

# --- unified model (headscale 0.28+: one tags list)

@test "unified: show prints the model and the tags list" {
  ureset
  tag show --node u-tagged
  [ "$rc" = 0 ]
  grep -q "^model: unified" "$T/out"
  grep -qx "tags (admin-held after registration): \[tag:aaa tag:exit\]" "$T/out"
  run ! grep -q "^forced" "$T/out"
}

@test "unified: add without --yes plans on tags, exits 1, no POST" {
  ureset
  tag add --node u-tagged --tag tag:task-runner
  [ "$rc" = 1 ]
  [ "$(posts)" = 0 ]
  grep -qx "tags: \[tag:aaa tag:exit\] -> \[tag:aaa tag:exit tag:task-runner\]" "$T/out"
}

@test "unified: add --yes on a tagged node keeps the other tags, verifies, and does not leak" {
  ureset
  tag add --node u-tagged --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  [ "$(body)" = '{"tags":["tag:aaa","tag:exit","tag:task-runner"]}' ]
  [ "$(utags 11)" = '["tag:aaa","tag:exit","tag:task-runner"]' ]
  no_leak
}

@test "unified: a first tag needs --yes and --allow-ownership-change" {
  ureset
  tag add --node u-owned --tag tag:task-runner
  [ "$rc" = 1 ]
  [ "$(posts)" = 0 ]
  grep -q "REMOVES that user ownership" "$T/out"
  grep -q "allow-ownership-change" "$T/err"
  ureset
  tag add --node u-owned --tag tag:task-runner --yes
  [ "$rc" = 2 ]
  [ "$(posts)" = 0 ]
  grep -q "allow-ownership-change" "$T/err"
  ureset
  tag add --node u-owned --tag tag:task-runner --yes --allow-ownership-change
  [ "$rc" = 0 ]
  [ "$(utags 12)" = '["tag:task-runner"]' ]
}

@test "unified: remove keeps the rest" {
  ureset
  tag remove --node u-tagged --tag tag:exit --yes
  [ "$rc" = 0 ]
  [ "$(utags 11)" = '["tag:aaa"]' ]
}

@test "unified: removing the last tag is refused without the flag, with or without --yes" {
  ureset
  tag remove --node u-one --tag tag:task-runner --yes
  [ "$rc" = 2 ]
  [ "$(posts)" = 0 ]
  grep -q "re-authentication" "$T/err"
  ureset
  tag remove --node u-one --tag tag:task-runner
  [ "$rc" = 2 ]
  [ "$(posts)" = 0 ]
  ureset
  tag remove --node u-one --tag tag:task-runner --yes --allow-ownership-change
  [ "$rc" = 0 ]
  [ "$(body)" = '{"tags":[]}' ]
}

@test "unified: add is idempotent, and a failed verification exits 3" {
  ureset
  tag add --node u-one --tag tag:task-runner --yes
  [ "$rc" = 0 ]
  [ "$(posts)" = 0 ]
  grep -q "(no change)" "$T/out"
  ureset
  : > "$FIX/noop"
  tag add --node u-tagged --tag tag:task-runner --yes
  [ "$rc" = 3 ]
  [ "$(posts)" = 1 ]
}

@test "an unrecognised node shape (no forced field, no tags) exits 2 without a POST" {
  ureset
  tag show --node odd
  [ "$rc" = 2 ]
  grep -q "unrecognised node shape" "$T/err"
  ureset
  tag add --node odd --tag tag:task-runner --yes
  [ "$rc" = 2 ]
  [ "$(posts)" = 0 ]
}

# --- key hygiene

@test "a trailing CR from HEADSCALE_API_KEY_CMD is stripped" {
  printf '%s\r\n' "$CANARY2" > "$KEYDIR/key-crlf"
  tagenv EXPECT_KEY="$CANARY2" HEADSCALE_API_KEY_CMD="cat '$KEYDIR/key-crlf'" -- show --node runner-1
  [ "$rc" = 0 ]
}

@test "a key with an inner CR or a shell character is rejected before any request" {
  tagenv "HEADSCALE_API_KEY=$(printf 'abc\rdef')" -- show --node runner-1
  [ "$rc" = 2 ]
  grep -q "unusable API key" "$T/err"
  [ ! -s "$CALLS" ]
  # shellcheck disable=SC2016 # a literal $ in the key
  tagenv 'HEADSCALE_API_KEY=ab$cd' -- show --node runner-1
  [ "$rc" = 2 ]
  [ ! -s "$CALLS" ]
}
