#!/usr/bin/env bats
# Tests of the tailguard image and its exit-node tracker (#391). The --decide cases run against the script in the
# checkout, or inside the image when TAILGUARD_IMAGE is set. The image tests need TAILGUARD_IMAGE and docker; without
# it they are skipped. `make test-tailguard` builds the image and runs all of them (CI: .github/components.json).

setup() {
  load ../helpers
  pin=$(tr -d '[:space:]' < "$REPO/TAILSCALE_VERSION")
}

# decide ROWS: the tracker's decision for the rows "ip name online selected tagged", with EXIT_NODE_PREFIX=my-exit.
decide() {
  if [ -n "${TAILGUARD_IMAGE:-}" ]; then
    printf '%b' "$1" | docker run --rm -i -e EXIT_NODE_PREFIX=my-exit --entrypoint sh "$TAILGUARD_IMAGE" \
      /usr/local/bin/track-exit-node.sh --decide
  else
    printf '%b' "$1" | EXIT_NODE_PREFIX=my-exit sh "$REPO/apps/tailguard/track-exit-node.sh" --decide
  fi
}

# need_image: skips the test without TAILGUARD_IMAGE. Call it in the test itself: a skip inside `run` only ends the
# subshell of `run`, and the test then fails on its assertions.
need_image() {
  [ -n "${TAILGUARD_IMAGE:-}" ] || skip "TAILGUARD_IMAGE is not set (make test-tailguard builds it)"
}

in_image() { docker run --rm --entrypoint sh "$TAILGUARD_IMAGE" -c "$1"; }

@test "decide: the selected exit node is online and tagged, so it is kept" {
  run decide '100.64.0.1 my-exit 1 1 1\n100.64.0.2 my-exit-1 1 0 1\n'
  assert_success
  assert_output "keep 100.64.0.1"
}

@test "decide: the selected exit node is offline, so the online tagged match is pinned" {
  run decide '100.64.0.1 my-exit 0 1 1\n100.64.0.2 my-exit-1 1 0 1\n'
  assert_success
  assert_output "pin 100.64.0.2"
}

@test "decide: the selected exit node lost the tag, so a tagged match is pinned" {
  run decide '100.64.0.1 my-exit 1 1 0\n100.64.0.2 my-exit-1 1 0 1\n'
  assert_success
  assert_output "pin 100.64.0.2"
}

@test "decide: a node that copies the name without the tag is not pinned" {
  run decide '100.64.0.3 my-exit 1 0 0\n100.64.0.2 my-exit-1 1 0 1\n'
  assert_success
  assert_output "pin 100.64.0.2"
}

@test "decide: no online tagged node with the prefix, so the tracker waits" {
  run decide '100.64.0.1 my-exit 0 0 1\n100.64.0.4 other-exit 1 0 1\n100.64.0.5 my-exit-2 1 0 0\n'
  assert_success
  assert_output "wait no-online-exit-node-matching-my-exit*-with-tag:exit"
}

@test "decide: no exit nodes at all, so the tracker waits" {
  run decide ''
  assert_success
  assert_output "wait no-online-exit-node-matching-my-exit*-with-tag:exit"
}

@test "image: tailscale and tailscaled are the repo pin" {
  need_image
  run in_image 'tailscale version | head -n1; tailscaled --version | head -n1'
  assert_success
  assert_output "$(printf '%s\n%s' "$pin" "$pin")"
}

@test "image: the scripts are in /usr/local/bin" {
  need_image
  run in_image 'for s in route-health.sh track-exit-node.sh verify.sh; do test -r /usr/local/bin/$s || echo missing $s; done'
  assert_success
  assert_output ""
}

@test "image: the peer agent (#393) is there and stops on a missing TG_PEERS_URL" {
  need_image
  run in_image 'tailguard-peer-agent; echo "rc=$?"'
  assert_output --partial "TG_PEERS_URL"
  assert_output --partial "rc=64"
}

@test "image: tailscaled starts and answers on its socket" {
  need_image
  run in_image 'tailscaled --tun=userspace-networking --state=mem: --socket=/tmp/t.sock >/tmp/log 2>&1 &
    i=0; while [ $i -lt 30 ]; do
      tailscale --socket=/tmp/t.sock status >/tmp/st 2>&1
      if grep -qiE "logged out|NeedsLogin" /tmp/st; then echo started; exit 0; fi
      i=$((i + 1)); sleep 1
    done; cat /tmp/st /tmp/log; exit 1'
  assert_success
  assert_output "started"
}

@test "image: the tracker starts and stops on a missing TG_LAN_ACCESS" {
  need_image
  run docker run --rm -e EXIT_NODE_PREFIX=my-exit --entrypoint sh "$TAILGUARD_IMAGE" /usr/local/bin/track-exit-node.sh
  assert_failure 64
  assert_output --partial "TG_LAN_ACCESS is not set"
}

# The upstream entrypoint exits on an empty TG_WEBUI_PORT; the compose file sets it empty when TG_STATUS_PORT is
# empty (the default). The headlamp entrypoint unsets it first. The fake upstream entrypoint prints what it gets.
@test "image: an empty TG_WEBUI_PORT is unset before the upstream entrypoint" {
  need_image
  run docker run --rm -e TG_WEBUI_PORT= --entrypoint sh "$TAILGUARD_IMAGE" -c \
    'printf "#!/bin/sh\necho \"port=\${TG_WEBUI_PORT-unset} args=\$*\"\n" > /tailguard/entrypoint.sh &&
     /usr/local/bin/headlamp-entrypoint.sh a b'
  assert_success
  assert_output "port=unset args=a b"
}

@test "image: a set TG_WEBUI_PORT reaches the upstream entrypoint" {
  need_image
  run docker run --rm -e TG_WEBUI_PORT=8088 --entrypoint sh "$TAILGUARD_IMAGE" -c \
    'printf "#!/bin/sh\necho \"port=\${TG_WEBUI_PORT-unset}\"\n" > /tailguard/entrypoint.sh &&
     /usr/local/bin/headlamp-entrypoint.sh'
  assert_success
  assert_output "port=8088"
}

@test "image: the entrypoint is the headlamp wrapper" {
  need_image
  run docker image inspect -f '{{json .Config.Entrypoint}}' "$TAILGUARD_IMAGE"
  assert_success
  assert_output '["/usr/local/bin/headlamp-entrypoint.sh"]'
}
