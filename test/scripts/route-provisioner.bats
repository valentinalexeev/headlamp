#!/usr/bin/env bats
# Tests for the reachability gate in ansible/roles/route-provisioner/templates/update-tailscale-split-routes.sh.j2.
# No network, no root: dig, bgpq4, tailscale, logger and timeout are the fakes in route-provisioner/bin, the template's
# few Jinja expressions are filled in with sed, and its two state directories are redirected to a temp dir. Ported
# from scripts/test/route-provisioner/run.sh (ADR 0004).

bats_require_minimum_version 1.5.0

setup() {
  load ../helpers
  command -v python3 > /dev/null 2>&1 || skip "python3 is not installed"
  tpl="$REPO/ansible/roles/route-provisioner/templates/update-tailscale-split-routes.sh.j2"
  T="$BATS_TEST_TMPDIR"
  CONF="$T/conf"
  WORK="$T/work"
  export T_ADV="$T/advertised" T_DNS="$T/dns"
  mkdir -p "$CONF" "$WORK"
  printf 'good.example\nblocked.example\n' > "$CONF/hosts.txt"
  printf 'direct-good.example\ndirect-blocked.example\n' > "$CONF/direct-hosts.txt"
  printf 'AS64999\n' > "$CONF/asns.txt"
  cat > "$T_DNS" << 'DNS'
good.example 192.0.2.10
blocked.example 203.0.113.20
direct-good.example 192.0.2.30
direct-blocked.example 203.0.113.40
DNS
}

# routes VERIFY: renders the template with route_verify_reachability=VERIFY and runs it; T_BLOCKED lists the
# addresses that do not connect
routes() {
  sed -e "s#/var/lib/tailscale-split-routes#$WORK#" -e "s#/etc/tailscale-split-routes#$CONF#" \
    -e 's#{{ route_min_prefix_v4 }}#8#' -e 's#{{ route_max_prefix_v4 }}#32#' \
    -e "s#{{ 'true' if route_verify_reachability else 'false' }}#$1#" \
    -e 's#{{ route_probe_ports | join(. .) }}#443#' \
    -e 's#{{ route_probe_timeout_seconds }}#1#' -e 's#{{ route_probe_attempts }}#2#' "$tpl" > "$T/script.sh"
  rm -f "$T_ADV" "${WORK:?}"/*
  PATH="$REPO/test/scripts/route-provisioner/bin:$PATH" bash "$T/script.sh"
}

# covered ADDRESS: whether an advertised prefix holds ADDRESS (yes or no)
covered() {
  python3 -c "
import ipaddress, sys
nets = [ipaddress.ip_network(x) for x in open(sys.argv[1]).read().strip().split(',')]
print('yes' if any(ipaddress.ip_address(sys.argv[2]) in n for n in nets) else 'no')" "$T_ADV" "$1"
}

@test "gate on: unreachable hosts give neither their ASN routes nor their /32" {
  T_BLOCKED="203.0.113.20 203.0.113.40" run routes true
  assert_success
  assert_output --partial 'UNREACHABLE: blocked.example 203.0.113.20'
  assert_output --partial 'Reachable hosts: 2 of 4'
  grep -q '192.0.2.30/32' "$T_ADV"
  run ! grep -q '203.0.113.40' "$T_ADV"
  # only reachable hosts feed the ASN list
  [ "$(cat "$WORK/generated-asns.txt")" = AS64500 ]
}

@test "an ASN that only a blocked host sits in is not expanded, and comes back once it is reachable" {
  printf 'blocked.example\ngood.example\n' > "$CONF/hosts.txt"
  export T_ASN_SPLIT=1
  T_BLOCKED="203.0.113.20" run routes true
  [ "$(cat "$WORK/generated-asns.txt")" = AS64500 ]
  T_BLOCKED="" run routes true
  grep -q AS64501 "$WORK/generated-asns.txt"
}

@test "an unreachable address inside a prefix a reachable host pulled in is carved out of it" {
  printf 'blocked.example\ngood.example\n' > "$CONF/hosts.txt"
  T_ASN_PREFIX=203.0.113.0/24 T_BLOCKED="203.0.113.20" run routes true
  assert_success
  [ "$(covered 203.0.113.20)" = no ]
  # the rest of the prefix is still advertised
  [ "$(covered 203.0.113.200)" = yes ]
}

@test "gate off: everything is published, as before" {
  T_BLOCKED="203.0.113.20 203.0.113.40" run routes false
  assert_success
  grep -q '203.0.113.40/32' "$T_ADV"
}

@test "nothing reachable: the advertised routes are left alone" {
  T_BLOCKED="192.0.2.10 203.0.113.20 192.0.2.30 203.0.113.40" run routes true
  assert_failure
  assert_output --partial 'Refusing to change Tailscale routes'
  [ ! -e "$T_ADV" ]
}

@test "a host that does not resolve is skipped with a warning" {
  printf 'nxdomain.example\ngood.example\n' > "$CONF/hosts.txt"
  T_BLOCKED="" run routes true
  assert_output --partial 'nxdomain.example does not resolve'
}
