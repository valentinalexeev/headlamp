#!/usr/bin/env bats
# Tests for scripts/check-compat.sh (#300) in a throwaway git repo. No network. Ported from
# scripts/test/check-compat/run_tests.sh (ADR 0004). The tests run in order on one repo: each adds a commit.

setup_file() {
  export G="$BATS_FILE_TMPDIR/repo"
  mkdir -p "$G"
  cd "$G" || return
  git init -q -b main .
  git config user.email t@t
  git config user.name t
  mkdir -p apps/node-control/internal/compat apps/agent apps/runner
  cat > apps/node-control/internal/compat/compat.json <<'J'
{"interfaces":{
 "agent-api":{"between":["node-control","agent"],"current":1,"accepted":{"min":1,"max":1},"covers":["apps/agent/api.go"]},
 "runner-api":{"between":["node-control","runner"],"current":1,"accepted":{"min":1,"max":1},"covers":["apps/runner/api.go"]}}}
J
  echo a > apps/agent/api.go
  echo r > apps/runner/api.go
  echo x > other.txt
  git add -A
  git commit -qm base
  git tag base
}

setup() {
  load ../helpers
  cd "$G" || return
}

compat() { bash "$REPO/scripts/check-compat.sh" base HEAD; }

@test "a change outside the interfaces passes" {
  echo y > other.txt
  git commit -qam "fix: other"
  run compat
  assert_success
}

@test "an interface change without the matrix fails" {
  echo a2 > apps/agent/api.go
  git commit -qam "feat: agent api"
  run compat
  assert_failure 1
  assert_output --partial "agent-api interface and changed"
}

@test "a declared unchanged interface passes" {
  git commit -q --allow-empty -m "docs: note" -m "compat: unchanged agent-api"
  run compat
  assert_success
  assert_output --partial "declared unchanged"
}

@test "the declaration covers only its interface" {
  echo r2 > apps/runner/api.go
  git commit -qam "feat: runner api"
  run compat
  assert_failure 1
  assert_output --partial "runner-api"
  refute_output --partial "agent-api interface and changed"
}

@test "a matrix change with the interfaces passes" {
  f=apps/node-control/internal/compat/compat.json
  sed -i.bak 's/"runner-api":{"between":\["node-control","runner"\],"current":1,"accepted":{"min":1,"max":1}/"runner-api":{"between":["node-control","runner"],"current":2,"accepted":{"min":1,"max":2}/' "$f"
  rm -f "$f.bak"
  git commit -qam "feat: runner api 2"
  run compat
  assert_success
}

@test "a covered file that is gone fails" {
  git rm -q apps/runner/api.go
  git commit -qm "refactor: move runner api"
  run compat
  assert_failure 1
  assert_output --partial "which does not exist"
}
