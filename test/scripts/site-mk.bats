#!/usr/bin/env bats
# Tests for mk/site.mk and scripts/deploy-fly.sh (#194) in a throwaway site repo with this checkout as the submodule
# vendor/headlamp, and a fake flyctl that records its directory and args. No Fly, no network. Ported from
# scripts/test/site-mk/run_tests.sh (ADR 0004). Each test gets a fresh site repo from one copy of the checkout.

setup_file() {
  load ../helpers
  load ../site_helpers
  site_git_env
  copy_checkout "$BATS_FILE_TMPDIR/core"
}

setup() {
  load ../helpers
  load ../site_helpers
  site_git_env
  core="$BATS_FILE_TMPDIR/core"
  site="$BATS_TEST_TMPDIR/site"
  new_site "$core" "$site"
  cd "$site" || return
  site="$(pwd -P)"
  mkdir -p fly/exit-node fly/node-control fly/headscale ansible bin
  echo "direct.example" > fly/exit-node/direct-hosts.txt
  echo "{}" > fly/node-control/nodes.json
  echo 'app = "x"' > fly/headscale/fly.toml
  echo "1.104.9" > TAILSCALE_VERSION
  printf 'H := vendor/headlamp\nFLY_APPS := exit-node node-control\ninclude $(H)/mk/site.mk\n' > Makefile
  printf '#!/bin/sh\n{ echo "pwd=$(pwd)"; echo "args=$*"; ls; } > "$FLY_LOG"\n' > bin/flyctl
  chmod +x bin/flyctl
  export FLYCTL="$site/bin/flyctl" FLY_LOG="$BATS_TEST_TMPDIR/fly.log"
  git add -A
  git commit -qm site
  hlv="$(tr -d '[:space:]' < vendor/headlamp/VERSION)"
}

args() { grep args "$FLY_LOG"; }

@test "deploy-exit-node from a subdirectory: pins as build args, vendored dir, overlay, clean submodule" {
  (cd ansible && make -s -C .. deploy-exit-node > /dev/null 2>&1)
  grep -q "args=deploy --build-arg TSVERSION=1.104.9" "$FLY_LOG" || fail "TSVERSION: $(args)"
  # The exit-node Dockerfile has no ARG VERSION.
  if grep -q "VERSION=$hlv" "$FLY_LOG"; then fail "exit-node got VERSION"; fi
  grep -q "pwd=$site/vendor/headlamp/apps/exit-node" "$FLY_LOG" || fail "pwd: $(grep pwd "$FLY_LOG")"
  grep -qx "direct-hosts.txt" "$FLY_LOG" || fail "the overlay file is not there during the deploy"
  assert_equal "$(git -C vendor/headlamp status --porcelain)" ""
}

@test "deploy-fly.sh from a subdirectory: node-control gets VERSION and TSVERSION" {
  (cd ansible && ../vendor/headlamp/scripts/deploy-fly.sh node-control > /dev/null 2>&1)
  grep -q "VERSION=$hlv" "$FLY_LOG" || fail "$(args)"
  grep -q "TSVERSION=1.104.9" "$FLY_LOG" || fail "$(args)"
}

@test "a build arg of the caller wins" {
  make -s deploy-exit-node ARGS="--build-arg TSVERSION=9.9.9" > /dev/null 2>&1
  grep -q "args=deploy --build-arg TSVERSION=9.9.9$" "$FLY_LOG" || fail "$(args)"
}

@test "plan-deploy-<app> prints and does not deploy" {
  run make -s plan-deploy-node-control
  [ ! -e "$FLY_LOG" ]
  assert_output --partial "would run in vendor/headlamp/apps/node-control"
}

@test "refusals: an unknown app, no overlay, a dirty submodule" {
  run make -s deploy-headscale-nope
  assert_failure
  rm -rf fly/headscale
  run vendor/headlamp/scripts/deploy-fly.sh headscale
  assert_failure
  assert_output --partial "no overlay"
  git checkout -q -- fly
  touch vendor/headlamp/stray
  run make -s deploy-exit-node
  assert_failure
  assert_output --partial "has changes"
}

@test "the pin guard: a submodule checkout that differs from the index" {
  git -C vendor/headlamp commit -q --allow-empty -m bump
  run make -s submodule-check
  assert_failure
  assert_output --partial "but the index pins"
  bumped="$(git -C vendor/headlamp rev-parse HEAD)"
  # make submodule may fail here (the old harness ignored its status), but it must not reset the bump.
  make -s submodule > /dev/null 2>&1 || true
  assert_equal "$(git -C vendor/headlamp rev-parse HEAD)" "$bumped"
  run make -s deploy-exit-node
  assert_failure
  git add vendor/headlamp
  run make -s submodule-check
  assert_success
}

@test "targets that need a value say so" {
  run make -s policy-diff
  assert_failure
  assert_output --partial "NODE_CONTROL_URL is not set"
  run make -s bump-tailscale-version
  assert_failure
  assert_output --partial "usage:"
}

@test "verify is read-only and plans every Fly app" {
  run make -s verify
  assert_success
  [ ! -e "$FLY_LOG" ]
  assert_output --partial "tailscale pin: 1.104.9"
  assert_equal "$(grep -c "would run in" <<< "$output")" 2
}

@test "a site with no TAILSCALE_VERSION uses the submodule pin" {
  git rm -q TAILSCALE_VERSION
  make -s deploy-exit-node > /dev/null 2>&1
  grep -q "TSVERSION=$(tr -d '[:space:]' < vendor/headlamp/TAILSCALE_VERSION)" "$FLY_LOG" || fail "$(args)"
}

@test "the example site repo: no recipes of its own, and it works with only its variables" {
  ex="$core/examples/private-repo"
  if grep -qE '^	' "$ex/Makefile"; then fail "the example Makefile has recipes"; fi
  sed 's|^export SOPS_AGE_KEY.*|export SOPS_AGE_KEY :=|' "$ex/Makefile" > Makefile
  run make -s help
  assert_output --partial "deploy-<app>"
  run make -s plan-deploy-headscale
  assert_output --partial "would run in vendor/headlamp/apps/headscale"
  cp "$ex/fly/deploy.sh" fly/deploy.sh
  chmod +x fly/deploy.sh
  # The deprecated fly/deploy.sh wrapper still works, from a subdirectory.
  run bash -c 'cd ansible && ../fly/deploy.sh --dry-run headscale'
  assert_output --partial "would run in"
}
