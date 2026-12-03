#!/usr/bin/env bats
# Checks that the images take site config mounted at runtime, so a deployment can run the published images as they are
# (#97). For each image: the env override reads the mounted file, and without the override the baked placeholder is
# still used (the overlay procedure keeps working). Needs docker; builds the images from this checkout, once per file.
# The tests run only when RUNTIME_CONFIG_IMAGES names the images ("headscale exit-node", or one of them), so that
# `make test-sh` does not build images: `make test-runtime-config [IMAGE=...]` sets it, and the images workflow runs it
# for the image it built (.github/components.json). Ported from scripts/test/runtime-config/run_tests.sh (ADR 0004).

setup_file() {
  [ -n "${RUNTIME_CONFIG_IMAGES:-}" ] || return 0
  docker info > /dev/null 2>&1 || return 0
  local root images
  root="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  images="$RUNTIME_CONFIG_IMAGES"
  case " $images " in *" headscale "*)
    docker build -q -t headlamp-test/headscale "$root/apps/headscale" > /dev/null && touch "$BATS_FILE_TMPDIR/headscale.ok"
    ;;
  esac
  case " $images " in *" exit-node "*)
    docker build -q --build-arg TSVERSION="$(cat "$root/TAILSCALE_VERSION")" -t headlamp-test/exit-node \
      "$root/apps/exit-node" > /dev/null && touch "$BATS_FILE_TMPDIR/exit-node.ok"
    ;;
  esac
}

setup() {
  load ../helpers
  [ -n "${RUNTIME_CONFIG_IMAGES:-}" ] || skip "RUNTIME_CONFIG_IMAGES is not set (make test-runtime-config sets it)"
  docker info > /dev/null 2>&1 || fail "docker is not running"
  # a directory the container user can read
  cfg="$BATS_TEST_TMPDIR/config"
  mkdir -p "$cfg"
  chmod 755 "$cfg"
}

# need IMAGE: skips the test when that image is not asked for; fails it when it was asked for but did not build
need() {
  case " $RUNTIME_CONFIG_IMAGES " in *" $1 "*) ;; *) skip "$1 is not in RUNTIME_CONFIG_IMAGES" ;; esac
  [ -e "$BATS_FILE_TMPDIR/$1.ok" ] || fail "the $1 image does not build"
}

# --- headscale

headscale_config() {
  # A mounted config that differs from the placeholder in a way configtest reports: its own policy path.
  sed -e 's#/etc/headscale/acl.json#/config/policy.json#' -e 's#/data/#/tmp/#g' \
    "$REPO/apps/headscale/headscale.yaml" > "$cfg/headscale.yaml"
  printf '{"tagOwners": {"tag:example": ["admin@"]}}\n' > "$cfg/policy.json"
  chmod 644 "$cfg"/*
}

configtest() { docker run --rm --entrypoint headscale "$@" headlamp-test/headscale configtest; }

@test "headscale: HEADSCALE_CONFIG reads the mounted config and its policy" {
  need headscale
  headscale_config
  run configtest -v "$cfg:/config:ro" -e HEADSCALE_CONFIG=/config/headscale.yaml
  assert_success
}

@test "headscale: HEADSCALE_POLICY_PATH overrides the policy path" {
  need headscale
  headscale_config
  run configtest -v "$cfg:/config:ro" -e HEADSCALE_CONFIG=/config/headscale.yaml \
    -e HEADSCALE_POLICY_PATH=/config/absent.json
  assert_failure
  assert_output --partial /config/absent.json
}

@test "headscale: without overrides the baked placeholder config is used" {
  need headscale
  run configtest
  assert_success
}

# --- exit-node

# routes [docker run args...]: runs update-direct-routes.sh with stubs for dig and tailscale; the test checks which
# file is read and what would be advertised, nothing else
routes() {
  local stub='mkdir -p /tmp/bin
printf "#!/bin/sh\necho 192.0.2.10\n" >/tmp/bin/dig
printf "#!/bin/sh\necho \"\$@\" >/tmp/advertised\n" >/app/tailscale
chmod +x /tmp/bin/dig /app/tailscale
PATH=/tmp/bin:$PATH /app/update-direct-routes.sh >/tmp/log 2>&1
grep -h "Resolving\|No routes resolved\|not found" /tmp/log; cat /tmp/advertised 2>/dev/null; true'
  docker run --rm "$@" --entrypoint sh headlamp-test/exit-node -c "$stub"
}

@test "exit-node: DIRECT_HOSTS_FILE reads the mounted list" {
  need exit-node
  printf 'mounted.example.com\n' > "$cfg/direct-hosts.txt"
  chmod 644 "$cfg/direct-hosts.txt"
  run routes -v "$cfg:/config:ro" -e DIRECT_HOSTS_FILE=/config/direct-hosts.txt
  assert_output --partial 'Resolving mounted.example.com'
  assert_output --partial -- '--advertise-routes=192.0.2.10/32'
}

@test "exit-node: without DIRECT_HOSTS_FILE the baked list is used" {
  need exit-node
  # The baked placeholder holds only comments: the script finds the file, resolves nothing and advertises nothing.
  run routes
  assert_output --partial 'No routes resolved'
  refute_output --partial 'mounted.example.com'
  refute_output --partial 'not found'
}
