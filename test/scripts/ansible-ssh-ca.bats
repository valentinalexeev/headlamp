#!/usr/bin/env bats
# shellcheck disable=SC2030,SC2031 # each test is its own subshell on purpose
# Runs the ssh-ca role with real ansible against a throwaway sshd directory on this machine (connection local, no
# root, no service). Checks the files, host certificate signing and renewal, idempotence, and `sshd -t` when sshd is
# installed. The real sshd login test is scripts/test/ssh-ca/e2e-docker.sh. Ported from
# ansible/roles/ssh-ca/tests/render.sh (ADR 0004).
#
# The tests share one sshd directory and build on each other in file order, like the life of a host: run this file
# whole, not one test alone.

setup_file() {
  command -v ansible-playbook > /dev/null 2>&1 || return 0
  local T="$BATS_FILE_TMPDIR" S="$BATS_FILE_TMPDIR/ssh" roles
  roles="$(cd "$BATS_TEST_DIRNAME/../../ansible/roles" && pwd)"
  mkdir -p "$S/sshd_config.d" "$S/auth_principals"
  for t in ed25519 ecdsa; do ssh-keygen -q -t "$t" -N '' -C "host-$t" -f "$S/ssh_host_${t}_key"; done
  cat > "$S/sshd_config" << EOF
Include $S/sshd_config.d/*.conf
HostKey $S/ssh_host_ed25519_key
HostKey $S/ssh_host_ecdsa_key
EOF
  for k in userca hostca hostca2; do ssh-keygen -q -t ed25519 -N '' -C "$k" -f "$T/$k"; done
  echo stale > "$S/auth_principals/olduser"
  cat > "$T/inv.yml" << EOF
all:
  hosts:
    node1:
      ansible_connection: local
      ansible_host: node1.example.com
      ansible_python_interpreter: $(command -v python3)
EOF
  printf -- '- hosts: all\n  gather_facts: false\n  roles: [ssh-ca]\n' > "$T/play.yml"
  # A copy of the role with owner/group dropped, when not root (the real role always writes root-owned files).
  if [ "$(id -u)" != 0 ]; then
    mkdir -p "$T/roles"
    cp -R "$roles/ssh-ca" "$T/roles/ssh-ca"
    find "$T/roles/ssh-ca/tasks" -name '*.yml' -exec sed -i.bak -E '/^[[:space:]]+(owner|group): root$/d' {} +
    roles="$T/roles"
  fi
  echo "$roles" > "$T/roles.path"
}

setup() {
  load ../helpers
  command -v ansible-playbook > /dev/null 2>&1 || skip "ansible-playbook is not installed"
  T="$BATS_FILE_TMPDIR"
  S="$T/ssh"
  roles="$(cat "$T/roles.path")"
  me="$(id -un)"
  sshd_bin="$(command -v sshd || ls /usr/sbin/sshd 2> /dev/null || true)"
  validate=false
  [ -z "$sshd_bin" ] || validate=true
  hc=(-e ssh_ca_host_certs=true -e "ssh_ca_host_ca_key=$T/hostca" -e '{"ssh_ca_host_key_types": ["ed25519", "ecdsa", "rsa"]}')
}

# role [extra args...]: applies the role; the output is in $output
role() {
  ANSIBLE_ROLES_PATH="$roles" ANSIBLE_NOCOLOR=1 ANSIBLE_LOCALHOST_WARNING=0 ANSIBLE_INVENTORY_UNPARSED_WARNING=0 \
    ansible-playbook -i "$T/inv.yml" "$T/play.yml" \
    -e "ssh_ca_sshd_dir=$S" -e ssh_ca_become=false -e ssh_ca_manage_service=false -e "ssh_ca_validate=$validate" \
    -e "ssh_ca_sshd_binary=${sshd_bin:-/nonexistent}" \
    -e "{\"ssh_ca_user_ca_keys\": [\"$(cat "$T/userca.pub")\"]}" \
    -e "{\"ssh_ca_principals\": [{\"user\": \"$me\", \"principals\": [\"deploy\", \"ops\"]}]}" \
    "$@"
}
changed() { sed -nE 's/.*changed=([0-9]+).*/\1/p' <<< "$output" | head -n 1; }
fingerprint() { ssh-keygen -l -f "$1" | cut -d" " -f2; }
signed_by() { ssh-keygen -L -f "$S/ssh_host_ed25519_key-cert.pub" | grep -q "Signing CA: ED25519 $(fingerprint "$1")"; }

@test "check mode passes and writes no drop-in" {
  run role --check "${hc[@]}"
  assert_success
  [ ! -e "$S/sshd_config.d/40-ssh-ca.conf" ]
}

@test "the first apply writes the CA keys, the principals and the drop-in" {
  run role "${hc[@]}"
  assert_success
  [ "$(cat "$S/ssh_ca_user_keys.pub")" = "$(cat "$T/userca.pub")" ]
  [ "$(cat "$S/auth_principals/$me")" = "$(printf 'deploy\nops')" ]
  # a stale principals file is removed
  [ ! -e "$S/auth_principals/olduser" ]
  D="$(cat "$S/sshd_config.d/40-ssh-ca.conf")"
  grep -qx "TrustedUserCAKeys $S/ssh_ca_user_keys.pub" <<< "$D"
  grep -qx "AuthorizedPrincipalsFile $S/auth_principals/%u" <<< "$D"
  [ "$(grep -c '^HostCertificate ' <<< "$D")" = 2 ]
}

@test "the first apply signs a certificate for each host key, with the host names, by the host CA" {
  for t in ed25519 ecdsa; do
    L="$(ssh-keygen -L -f "$S/ssh_host_${t}_key-cert.pub")"
    grep -q "host certificate" <<< "$L"
    names="$(sed -n '/Principals:/,/Critical Options:/p' <<< "$L" | sed '1d;$d' | tr -d ' \t' | sort | paste -sd, -)"
    [ "$names" = node1,node1.example.com ]
    grep -q "Signing CA: ED25519 $(fingerprint "$T/hostca.pub")" <<< "$L"
  done
  # no rsa certificate: there is no rsa host key
  [ ! -e "$S/ssh_host_rsa_key-cert.pub" ]
}

@test "sshd -t accepts the result" {
  [ "$validate" = true ] || skip "sshd is not installed"
  run "$sshd_bin" -t -f "$S/sshd_config"
  # not root: sshd may refuse for privilege separation or file owners only
  [ "$status" -eq 0 ] || grep -qi "privilege separation\|must be owned by root\|bad owner" <<< "$output"
}

@test "a second apply changes nothing and keeps the certificate" {
  before="$(cat "$S/ssh_host_ed25519_key-cert.pub")"
  run role "${hc[@]}"
  assert_success
  [ "$(changed)" = 0 ]
  [ "$(cat "$S/ssh_host_ed25519_key-cert.pub")" = "$before" ]
}

@test "without a host CA, a due certificate is kept and a warning is printed" {
  before="$(cat "$S/ssh_host_ed25519_key-cert.pub")"
  run role -e ssh_ca_host_certs=true -e '{"ssh_ca_host_cert_names": ["node1", "node1.example.com", "extra.example.com"]}'
  assert_output --partial "failed=0"
  assert_output --partial "needs signing (other names)"
  [ "$(cat "$S/ssh_host_ed25519_key-cert.pub")" = "$before" ]
}

@test "another host CA: the certificate is signed again" {
  run role -e ssh_ca_host_certs=true -e "ssh_ca_host_ca_key=$T/hostca2"
  assert_output --partial "failed=0"
  signed_by "$T/hostca2.pub"
}

@test "a renewal window longer than the validity makes the certificate due every run" {
  renew=(-e ssh_ca_host_certs=true -e "ssh_ca_host_ca_key=$T/hostca" -e ssh_ca_host_cert_validity=+10d
    -e ssh_ca_host_cert_renew_days=30)
  run role "${renew[@]}"
  assert_output --partial "failed=0"
  # the CA changed back
  signed_by "$T/hostca.pub"
  run role "${renew[@]}"
  assert_output --partial "expires in"
}

@test "host certificates off: the drop-in names no HostCertificate" {
  run role
  assert_success
  ! grep -q HostCertificate "$S/sshd_config.d/40-ssh-ca.conf"
}

@test "refusals: an empty CA list, a principal with a comma, a config without Include" {
  run role -e '{"ssh_ca_user_ca_keys": []}'
  assert_output --partial "ssh_ca_user_ca_keys must hold"
  run role -e '{"ssh_ca_principals": [{"user": "root", "principals": ["a,b"]}]}'
  assert_output --partial "ssh_ca_user_ca_keys must hold"
  sed -i.bak '/^Include/d' "$S/sshd_config"
  run role
  assert_output --partial "does not include"
}
