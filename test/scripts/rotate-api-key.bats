#!/usr/bin/env bats
# Tests for the argument handling of scripts/rotate-headscale-api-key.sh. No network. Ported from
# scripts/test/rotate-api-key/run_tests.sh (ADR 0004).

setup() {
  load ../helpers
  rotate="$REPO/scripts/rotate-headscale-api-key.sh"
}

@test "rotate requires HS_APP" {
  HS_APP='' run "$rotate" --status
  assert_failure
}

@test "rotate rejects an unknown mode" {
  HS_APP=x run "$rotate" --bogus
  assert_failure 64
}

@test "dry-run shows the configured steps" {
  HS_APP=x STAGE_APPS="a b" HS_URL=https://hs.example DEPLOY_CMD="deploy a" run "$rotate" --dry-run
  assert_success
  assert_output --partial "on: a b"
  assert_output --partial "deploy a"
}

@test "rotate requires HS_URL and STAGE_APPS" {
  HS_APP=x run "$rotate"
  assert_failure
}
