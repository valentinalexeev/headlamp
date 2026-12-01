#!/usr/bin/env bats
# Tests for scripts/tf-run.sh and .githooks/pre-commit with a stub sops and terraform (tf-run/bin) in throwaway git
# repos. No cloud, no real keys. Ported from scripts/test/tf-run/run_tests.sh (ADR 0004).

setup() {
  load ../helpers
  export PATH="$REPO/test/scripts/tf-run/bin:$PATH" SOPS_AGE_KEY=stub GIT_CONFIG_GLOBAL=/dev/null \
    GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
  SP="$BATS_TEST_TMPDIR"
}

# newrepo NAME [remote]: a site repo with tf-run.sh, the hooks and an encrypted state of serial 1, as the working dir.
newrepo() {
  R="$SP/$1"
  mkdir -p "$R/terraform" "$R/scripts"
  cd "$R" || return
  git init -q -b main
  git config core.hooksPath "$REPO/.githooks"
  cp "$REPO/scripts/tf-run.sh" scripts/
  cp "$REPO/.gitattributes" .
  printf 'creation_rules:\n  - age: age1testrecipient1,age1backuprecipient2\n' > .sops.yaml
  echo '{"serial": 1, "resources": ["r1"]}' > terraform/terraform.tfstate
  sops -e --config /dev/null --age x -i terraform/terraform.tfstate
  mv terraform/terraform.tfstate terraform/terraform.tfstate.enc.json
  echo 'resource "x" "y" {}' > terraform/main.tf
  git add -A
  git commit -q -m init
  if [ "${2:-}" = remote ]; then
    git init -q --bare -b main "$SP/$1.git"
    git remote add origin "$SP/$1.git"
    git push -q -u origin main
  fi
}

serial_enc() {
  sops -d terraform/terraform.tfstate.enc.json | python3 -c 'import sys,json;print(json.load(sys.stdin)["serial"])'
}

no_plaintext() {
  [ ! -e terraform/terraform.tfstate ] && [ ! -e terraform/terraform.tfstate.backup ] \
    && [ ! -e terraform/secrets.auto.tfvars.json ]
}

@test "plan leaves the encrypted state as it is" {
  newrepo t1
  before=$(git rev-parse HEAD)
  sum=$(shasum terraform/terraform.tfstate.enc.json)
  run ./scripts/tf-run.sh plan
  assert_success
  assert_equal "$(git rev-parse HEAD)" "$before"
  assert_equal "$(shasum terraform/terraform.tfstate.enc.json)" "$sum"
  no_plaintext
}

@test "a successful apply encrypts the state again and commits it" {
  newrepo t2
  run ./scripts/tf-run.sh apply
  assert_success
  assert_equal "$(serial_enc)" 2
  git log -1 --format=%s | grep -q 'state after apply (serial 2)'
  assert_equal "$(git status --porcelain)" ""
  no_plaintext
}

@test "a failed (partial) apply still saves the state and returns its exit code" {
  newrepo t3
  STUB_APPLY_RC=1 run ./scripts/tf-run.sh apply
  assert_failure 1
  assert_equal "$(serial_enc)" 2
  git log -1 --format=%s | grep -q 'possibly partial'
  no_plaintext
}

@test "a dirty terraform/ stops apply, ALLOW_DIRTY=1 overrides, plan only warns" {
  newrepo t4
  echo '# edit' >> terraform/main.tf
  run ./scripts/tf-run.sh apply
  assert_failure
  assert_equal "$(serial_enc)" 1
  run ./scripts/tf-run.sh plan
  assert_success
  ALLOW_DIRTY=1 run ./scripts/tf-run.sh apply
  assert_success
  assert_equal "$(serial_enc)" 2
}

@test "a leftover plaintext state stops a run, and save recovers it" {
  newrepo t5
  echo '{"serial": 7, "resources": ["unsaved"]}' > terraform/terraform.tfstate
  run ./scripts/tf-run.sh plan
  assert_failure
  [ -e terraform/terraform.tfstate ]
  run ./scripts/tf-run.sh save
  assert_success
  assert_equal "$(serial_enc)" 7
  no_plaintext
}

@test "a repo behind its upstream stops apply, ALLOW_STALE=1 overrides" {
  newrepo t6 remote
  git clone -q "$SP/t6.git" "$SP/t6b" 2> /dev/null
  (cd "$SP/t6b" && echo x > f && git add f && git commit -q -m other && git push -q)
  run ./scripts/tf-run.sh apply
  assert_failure
  assert_equal "$(serial_enc)" 1
  ALLOW_STALE=1 run ./scripts/tf-run.sh apply
  assert_success
}

@test "with an upstream, the state commit is pushed" {
  newrepo t7 remote
  ./scripts/tf-run.sh apply > /dev/null 2>&1
  assert_equal "$(git rev-parse HEAD)" "$(git --git-dir="$SP/t7.git" rev-parse main)"
}

@test "a failed encrypt keeps the plaintext state, and save recovers it" {
  newrepo t8
  STUB_SOPS_FAIL_ENC=1 run ./scripts/tf-run.sh apply
  assert_failure
  [ -s terraform/terraform.tfstate ]
  grep -q r2 terraform/terraform.tfstate
  assert_equal "$(serial_enc)" 1
  [ ! -e terraform/secrets.auto.tfvars.json ]
  run ./scripts/tf-run.sh save
  assert_success
  assert_equal "$(serial_enc)" 2
}

@test "SIGINT during apply stops terraform and still saves the state" {
  newrepo t9
  python3 - "$SP/t9" <<'PY'
import subprocess, signal, time, os, sys
p = subprocess.Popen(["./scripts/tf-run.sh", "apply"], cwd=sys.argv[1], start_new_session=True,
                     env=dict(os.environ, STUB_APPLY_SLEEP="30"),
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
time.sleep(3)
os.killpg(p.pid, signal.SIGINT)
p.wait(timeout=30)
PY
  assert_equal "$(serial_enc)" 2
  no_plaintext
}

@test "the pre-commit hook refuses plaintext state, unencrypted *.enc.json and age keys" {
  newrepo t10
  echo '{"serial": 9}' > terraform/terraform.tfstate
  git add -f terraform/terraform.tfstate
  run git commit -q -m x
  assert_failure
  git reset -q
  rm -f terraform/terraform.tfstate
  echo '{"not":"encrypted"}' > terraform/bad.enc.json
  git add -f terraform/bad.enc.json
  run git commit -q -m x
  assert_failure
  git reset -q
  rm -f terraform/bad.enc.json
  printf 'k=%s\n' "AGE-SECRET-KEY-1$(printf 'Q%.0s' $(seq 1 55))" > leak.txt
  git add leak.txt
  run git commit -q -m x
  assert_failure
}

@test "the pre-commit hook lets an ordinary file and an encrypted *.enc.json pass" {
  newrepo t11
  echo hello > ok.txt
  git add ok.txt
  run git commit -q -m ok
  assert_success
  cp terraform/terraform.tfstate.enc.json terraform/x.enc.json
  git add terraform/x.enc.json
  run git commit -q -m enc
  assert_success
}
