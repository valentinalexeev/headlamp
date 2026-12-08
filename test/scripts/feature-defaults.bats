#!/usr/bin/env bats
# Tests for scripts/check-feature-defaults.sh. Ported from scripts/test/feature-defaults/run.sh (ADR 0004).

bats_require_minimum_version 1.5.0

setup() {
  load ../helpers
  chk="$REPO/scripts/check-feature-defaults.sh"
  roles="$BATS_TEST_TMPDIR/roles"
  allow="$BATS_TEST_TMPDIR/allow"
  mkdir -p "$roles/r1/defaults"
  : > "$allow"
}

defaults() { printf '%b' "$1" > "$roles/r1/defaults/main.yml"; }

@test "an off default passes" {
  defaults 'x_enabled: false\ny: true\n'
  run "$chk" "$roles" "$allow"
  assert_success
  assert_output "feature defaults: OK"
}

@test "a new on default fails and names the variable" {
  defaults 'x_enabled: true\n'
  run -1 "$chk" "$roles" "$allow"
  assert_output --partial "x_enabled defaults to on"
  assert_output --partial "'r1 x_enabled'"
}

@test "a quoted yes with a comment fails" {
  defaults 'x_enabled: "yes"  # c\n'
  run -1 "$chk" "$roles" "$allow"
}

@test "a .yaml defaults file is checked too" {
  printf 'x_enabled: on\n' > "$roles/r1/defaults/extra.yaml"
  run -1 "$chk" "$roles" "$allow"
}

@test "an allowlisted role and variable pass" {
  defaults 'x_enabled: true\n'
  echo 'r1 x_enabled' > "$allow"
  run "$chk" "$roles" "$allow"
  assert_success
}

@test "an allow entry for another role does not count" {
  defaults 'x_enabled: true\n'
  echo 'r2 x_enabled' > "$allow"
  run -1 "$chk" "$roles" "$allow"
}

@test "the repository tree passes" {
  run "$chk"
  assert_success
}
