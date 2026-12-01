#!/usr/bin/env bats
# Tests for scripts/ssh-cert-sign.sh with a real ssh-keygen and ssh-agent. No network, no hosts. Ported from
# scripts/test/ssh-ca/run_tests.sh (ADR 0004).

setup_file() {
  local T="$BATS_FILE_TMPDIR"
  ssh-keygen -q -t ed25519 -N '' -C ca -f "$T/ca"
  ssh-keygen -q -t ed25519 -N '' -C hostca -f "$T/hostca"
  ssh-keygen -q -t ed25519 -N 'secret' -C locked -f "$T/locked"
}

setup() {
  load ../helpers
  sign="$REPO/scripts/ssh-cert-sign.sh"
  K="$BATS_FILE_TMPDIR"
  O="$BATS_TEST_TMPDIR/out"
  ca_fp="$(ssh-keygen -l -f "$K/ca.pub" | awk '{print $2}')"
}

# principals: the principals of the certificate listing in $L, one per line.
principals() { sed -n "/Principals:/,/Critical Options:/p" <<<"$L" | sed "1d;\$d" | tr -d " \t"; }
# has TEXT: the certificate listing in $L has TEXT (a fixed string).
has() { grep -qF -- "$1" <<<"$L" || fail "no '$1' in: $L"; }
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }

@test "a default run makes a user certificate of the CA with safe defaults" {
  SSH_CA_KEY="$(cat "$K/ca")" run "$sign" --out "$O" --id gha-42
  assert_success
  L="$(ssh-keygen -L -f "$O/id_ed25519-cert.pub")"
  has "user certificate"
  has "Signing CA: ED25519 $ca_fp"
  has 'Key ID: "gha-42"'
  assert_equal "$(principals)" deploy
  assert_equal "$(sed -n "/Extensions:/,\$p" <<<"$L" | sed 1d | tr -d " \t")" permit-pty
  sed -n "/Critical Options:/,/Extensions:/p" <<<"$L" | grep -q "(none)"
  from="$(sed -nE 's/.*Valid: from ([^ ]+) to ([^ ]+).*/\1/p' <<<"$L")"
  to="$(sed -nE 's/.*Valid: from ([^ ]+) to ([^ ]+).*/\2/p' <<<"$L")"
  span="$(python3 -c "import datetime as d,sys;f=d.datetime.fromisoformat;print(int((f(sys.argv[2])-f(sys.argv[1])).total_seconds()))" "$from" "$to")"
  # 5 minutes back for clock skew, 30 ahead.
  assert_equal "$span" 2100
  assert_equal "$(mode "$O/id_ed25519")" 600
  assert_equal "$(mode "$O")" 700
  [ ! -e "$O/known_hosts" ]
}

@test "the CA private key is not in the output" {
  SSH_CA_KEY="$(cat "$K/ca")" "$sign" --out "$O" --id gha-42 > "$BATS_TEST_TMPDIR/log" 2>&1
  ca="$(awk '{print $2}' "$K/ca.pub")"
  for f in "$O"/* "$BATS_TEST_TMPDIR/log"; do
    if [ "$(ssh-keygen -y -P '' -f "$f" 2>/dev/null | awk '{print $2}')" = "$ca" ]; then
      fail "$f holds the CA key"
    fi
  done
}

@test "principals, validity, source address and host CA options" {
  SSH_CA_KEY="$(cat "$K/ca")" run "$sign" --out "$O" --id gha-43 --principals deploy,ops --validity +2h \
    --source-address 100.64.0.0/10,fd7a:115c:a1e0::/48 --host-ca-pub "$K/hostca.pub" --host-pattern '*.vpn.example.com'
  assert_success
  L="$(ssh-keygen -L -f "$O/id_ed25519-cert.pub")"
  assert_equal "$(principals | paste -sd, -)" deploy,ops
  has "source-address 100.64.0.0/10,fd7a:115c:a1e0::/48"
  assert_equal "$(cat "$O/known_hosts")" "@cert-authority *.vpn.example.com $(cat "$K/hostca.pub")"
}

@test "agent mode signs with a CA key that is only in an agent" {
  eval "$(ssh-agent -s)" > /dev/null
  ssh-add -q "$K/ca" 2> /dev/null
  SSH_CA_PUB="$K/ca.pub" run "$sign" --out "$O" --id op-1
  status_sign=$status
  L="$(ssh-keygen -L -f "$O/id_ed25519-cert.pub" 2>/dev/null || true)"
  kill "$SSH_AGENT_PID" 2> /dev/null || true
  [ "$status_sign" -eq 0 ]
  has "Signing CA: ED25519 $ca_fp"
}

# refuse MESSAGE ARGS...: the command fails and its output has MESSAGE.
refuse() {
  local m="$1"
  shift
  run "$@" < /dev/null
  assert_failure
  assert_output --partial -- "$m"
}

@test "refuses: no CA" {
  refuse "set SSH_CA_KEY" env -u SSH_CA_KEY -u SSH_CA_PUB "$sign" --out "$O" --id a
}

@test "refuses: missing or bad arguments" {
  k="$(cat "$K/ca")"
  refuse "--out is required" env SSH_CA_KEY="$k" "$sign" --id a
  refuse "--id is required" env SSH_CA_KEY="$k" "$sign" --out "$O"
  refuse "--id: use" env SSH_CA_KEY="$k" "$sign" --out "$O" --id 'a b'
  refuse "--principals" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --principals 'a b'
  refuse "--source-address" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --source-address 'any'
  refuse "go together" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --host-ca-pub "$K/hostca.pub"
  refuse "unknown argument" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --nope
}

@test "refuses: a validity out of range or in another unit" {
  k="$(cat "$K/ca")"
  refuse "from +1m to +24h" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --validity +25h
  refuse "+Nm or +Nh" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --validity +1w
  refuse "from +1m to +24h" env SSH_CA_KEY="$k" "$sign" --out "$O" --id a --validity +0m
}

@test "refuses: a key with a passphrase, or not a key" {
  refuse "not a usable private key" env SSH_CA_KEY="$(cat "$K/locked")" SSH_ASKPASS=/bin/false \
    SSH_ASKPASS_REQUIRE=never "$sign" --out "$O" --id a
  refuse "not a usable private key" env SSH_CA_KEY="not a key" "$sign" --out "$O" --id a
}
