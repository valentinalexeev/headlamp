#!/usr/bin/env bats
# Tests for apps/exit-node/health.sh (#196) with a fake tailscale, iptables, /proc and wget. No network. Ported from
# scripts/test/exit-node-health/run_tests.sh (ADR 0004).

setup() {
  load ../helpers
  script="$REPO/apps/exit-node/health.sh"
  T="$BATS_TEST_TMPDIR"
  mkdir -p "$T/bin" "$T/proc/sys/net/ipv4"
  # The fakes read their answer from files in $T.
  printf '#!/bin/sh\ncat "$FAKE/status.json"\n' > "$T/bin/tailscale"
  printf '#!/bin/sh\ncat "$FAKE/nat.txt"\n' > "$T/bin/iptables"
  printf '#!/bin/sh\necho call >> "$FAKE/wget.calls"\nexit "$(cat "$FAKE/wget.rc")"\n' > "$T/bin/wget"
  chmod +x "$T/bin/"*
  printf '{"BackendState": "Running", "Self": {"AllowedIPs": ["100.64.0.1/32", "0.0.0.0/0", "::/0"]}}' \
    > "$T/status.json"
  echo 1 > "$T/proc/sys/net/ipv4/ip_forward"
  echo '-A POSTROUTING -o eth0 -j MASQUERADE' > "$T/nat.txt"
  echo 0 > "$T/wget.rc"
}

health() {
  FAKE=$T PATH="$T/bin:$PATH" HEALTH_TAILSCALE="$T/bin/tailscale" HEALTH_PROC="$T/proc" \
    HEALTH_IPTABLES="$T/bin/iptables" HEALTH_CACHE="$T/cache" HEALTH_NO_REQUEST=1 sh "$script"
}

@test "all good gives 200" {
  run health
  assert_output --partial "200 OK"
  assert_output --partial "ok: tailscaled exit-node forwarding nat egress"
}

@test "tailscaled not running gives 503" {
  printf '{"BackendState": "NeedsLogin"}' > "$T/status.json"
  run health
  assert_output --partial "503"
  assert_output --partial "failed: tailscaled exit-node"
}

@test "no approved exit route gives 503" {
  printf '{"BackendState": "Running", "Self": {"AllowedIPs": ["100.64.0.1/32"]}}' > "$T/status.json"
  run health
  assert_output --partial "503"
  assert_output --partial "failed: exit-node"
}

@test "forwarding off gives 503" {
  echo 0 > "$T/proc/sys/net/ipv4/ip_forward"
  run health
  assert_output --partial "503"
  assert_output --partial "failed: forwarding"
}

@test "no MASQUERADE gives 503" {
  : > "$T/nat.txt"
  run health
  assert_output --partial "503"
  assert_output --partial "failed: nat"
}

@test "no internet gives 503" {
  echo 4 > "$T/wget.rc"
  run health
  assert_output --partial "503"
  assert_output --partial "failed: egress"
}

@test "the egress result is cached within the TTL" {
  health > /dev/null
  health > /dev/null
  [ "$(wc -l < "$T/wget.calls")" -eq 1 ]
}

@test "the answer has a matching Content-Length" {
  out=$(health)
  body=$(printf '%s' "$out" | awk 'f{print} /^\r?$/{f=1}')
  len=$(printf '%s' "$out" | sed -n 's/^Content-Length: \([0-9]*\).*/\1/p')
  [ "$len" -eq $((${#body} + 1)) ]
}
