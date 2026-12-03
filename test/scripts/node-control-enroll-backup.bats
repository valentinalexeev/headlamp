#!/usr/bin/env bats
# Tests for apps/node-control/scripts/enroll-backup.sh against a fake fly and a fake sops (node-control/bin); real age
# and jq are used. No network, no Fly. Ported from apps/node-control/scripts/test_enroll_backup.sh (ADR 0004).

setup() {
  load ../helpers
  for tool in age age-keygen jq; do
    command -v "$tool" > /dev/null 2>&1 || skip "$tool is not installed"
  done
  script="$REPO/apps/node-control/scripts/enroll-backup.sh"
  t="$BATS_TEST_TMPDIR"
  export PATH="$REPO/test/scripts/node-control/bin:$PATH"
  export FAKE_FLY_LOG="$t/fly.log" FAKE_FLY_STDIN="$t/stdin.json" FAKE_EXPORT="$t/export.json"
  unset FAKE_FLY_FAIL
  : > "$FAKE_FLY_LOG"
  cat > "$FAKE_EXPORT" << 'JSON'
{"seq": 7, "devices": [
  {"id": 1, "name": "secret-phone-name", "owner": "secret-owner", "client": "clash", "expires_at": 4000000000, "revoked": false, "epoch": 0,
   "uuids": {"auto": "11111111-aaaa-4bbb-8ccc-000000000001", "direct": "11111111-aaaa-4bbb-8ccc-000000000002", "exit": "11111111-aaaa-4bbb-8ccc-000000000003"}},
  {"id": 5, "name": "other", "owner": "o", "client": "clash", "expires_at": 4000000000, "revoked": true, "epoch": 2,
   "uuids": {"auto": "22222222-aaaa-4bbb-8ccc-000000000001"}}],
 "approvals": [{"name": "ing", "fingerprint": "fp", "approved_at": 1, "node_id": 3, "machine_key": "mk"}]}
JSON
  age-keygen -o "$t/key.txt" > /dev/null 2>&1
  recipient=$(grep -o 'age1[a-z0-9]*' "$t/key.txt" | head -1)
}

backup() { sh "$script" "$@"; }
# GNU stat first: on Linux, `stat -f` is the file system status and succeeds with another answer
mode() { stat -c %a "$1" 2> /dev/null || stat -f %Lp "$1"; }
no_temp_files() { [ "$(find "$t" -maxdepth 1 -name '.enroll-backup.*' | wc -l | tr -d ' ')" = 0 ]; }

@test "argument checks are usage errors (exit 2)" {
  run backup
  assert_failure 2
  run backup frobnicate app f --plaintext
  assert_failure 2
  # an encryption choice is required
  run backup backup app "$t/o"
  assert_failure 2
  # an app name that starts with - is refused
  run backup backup -x "$t/o" --plaintext
  assert_failure 2
  run backup backup app "$t/o" --age
  assert_failure 2
  # --force is restore-only
  run backup backup app "$t/o" --age "$recipient" --force
  assert_failure 2
  # restore refuses a recipient
  run backup restore app "$t/o" --age "$recipient"
  assert_failure 2
  run backup restore app "$t/o" --age-identity
  assert_failure 2
}

@test "an age backup reports counts only and writes a 0600 file with no names or UUIDs" {
  out=$t/backup.age
  run backup backup myapp "$out" --age "$recipient"
  assert_success
  assert_output "backup written: $out (2 devices, 1 approvals, id counter 7; encryption: age)"
  refute_output --partial secret
  [ "$(mode "$out")" = 600 ]
  [ "$(grep -c 'aaaa-4bbb\|secret-phone-name\|secret-owner' "$out")" = 0 ]
  grep -q 'node-control enroll-export' "$FAKE_FLY_LOG"
  no_temp_files
}

@test "an existing file is never overwritten" {
  out=$t/backup.age
  backup backup myapp "$out" --age "$recipient" > /dev/null 2>&1
  run backup backup myapp "$out" --age "$recipient"
  assert_failure 2
  [ "$(age -d -i "$t/key.txt" "$out" | jq '.seq')" = 7 ]
}

@test "restore sends exactly the exported JSON to enroll-import, and passes --force on" {
  out=$t/backup.age
  backup backup myapp "$out" --age "$recipient" > /dev/null 2>&1
  : > "$FAKE_FLY_LOG"
  run backup restore myapp "$out" --age-identity "$t/key.txt"
  assert_success
  [ "$(jq -S . "$FAKE_FLY_STDIN")" = "$(jq -S . "$FAKE_EXPORT")" ]
  [ "$(head -1 "$FAKE_FLY_LOG")" = "node-control enroll-import -json -" ]
  : > "$FAKE_FLY_LOG"
  run backup restore myapp "$out" --age-identity "$t/key.txt" --force
  [ "$(head -1 "$FAKE_FLY_LOG")" = "node-control enroll-import -json - -force" ]
}

@test "bad restore inputs never reach the app" {
  printf 'not an export' > "$t/garbage"
  run backup restore myapp "$t/garbage" --plaintext
  assert_failure 2
  [ ! -s "$FAKE_FLY_LOG" ]
  run backup restore myapp "$t/missing" --plaintext
  assert_failure 2
}

@test "a bad or failed export writes nothing" {
  printf 'not json at all' > "$FAKE_EXPORT"
  run backup backup myapp "$t/x1" --age "$recipient"
  [ ! -e "$t/x1" ]
  # an export with no devices is refused
  printf '{"seq":1,"devices":[],"approvals":[]}' > "$FAKE_EXPORT"
  run backup backup myapp "$t/x2" --age "$recipient"
  [ ! -e "$t/x2" ]
  run env FAKE_FLY_FAIL=1 sh "$script" backup myapp "$t/x3" --age "$recipient"
  [ ! -e "$t/x3" ]
  no_temp_files
}

@test "a null approvals list (as the live app exports it) is valid and counts as 0" {
  jq '.approvals = null' "$FAKE_EXPORT" > "$t/null.json"
  cp "$t/null.json" "$FAKE_EXPORT"
  run backup backup myapp "$t/n1.json" --plaintext
  assert_success
  assert_output "backup written: $t/n1.json (2 devices, 0 approvals, id counter 7; encryption: plain)"
  [ -e "$t/n1.json" ]
}

@test "plaintext only when asked: equal to the export, mode 0600" {
  run backup backup myapp "$t/plain.json" --plaintext
  assert_success
  [ "$(jq -S . "$t/plain.json")" = "$(jq -S . "$FAKE_EXPORT")" ]
  [ "$(mode "$t/plain.json")" = 600 ]
}

@test "sops: encrypted from stdin with the file name for the creation rules, and round-trips" {
  run backup backup myapp "$t/enroll.sops.json" --sops
  assert_success
  grep -q -- "--filename-override $t/enroll.sops.json" "$FAKE_FLY_LOG"
  grep -q -- '--input-type json --output-type json' "$FAKE_FLY_LOG"
  [ "$(grep -c 'aaaa-4bbb' "$t/enroll.sops.json")" = 0 ]
  : > "$FAKE_FLY_LOG"
  run backup restore myapp "$t/enroll.sops.json" --sops
  [ "$(jq -S . "$FAKE_FLY_STDIN")" = "$(jq -S . "$FAKE_EXPORT")" ]
}
