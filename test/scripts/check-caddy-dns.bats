#!/usr/bin/env bats
# Tests for scripts/check-caddy-dns.sh (#568).

bats_require_minimum_version 1.5.0

setup() {
  load ../helpers
  chk="$REPO/scripts/check-caddy-dns.sh"
  tree="$BATS_TEST_TMPDIR/tree"
  from="$tree/ansible/roles/reality-ingress/files/caddy-dns"
  copy="$tree/examples/compose/control/caddy/dns"
  mkdir -p "$from" "$copy" "$tree/.github"
  echo '[{"image": "caddy-dns", "args": {"DNS_PLUGINS": "github.com/caddy-dns/one@v1.0.0 github.com/caddy-dns/two@v2.1.0"}}]' \
    > "$tree/.github/components.json"
  for p in one two; do echo "tls $p" | tee "$from/$p.caddy" > "$copy/$p.caddy"; done
  echo 'build with github.com/caddy-dns/one@v1.0.0, or @<version>.' > "$tree/README.md"
}

@test "equal files and versions pass" {
  run "$chk" "$tree"
  assert_success
  assert_output "caddy dns: OK"
}

@test "a copy that differs fails and gives the command" {
  echo changed > "$copy/two.caddy"
  run "$chk" "$tree"
  assert_failure
  assert_output --partial "two.caddy differs"
  assert_output --partial "cp ansible/roles/reality-ingress/files/caddy-dns/two.caddy"
}

@test "a provider file without a plugin in the image fails" {
  echo x | tee "$from/three.caddy" > "$copy/three.caddy"
  run "$chk" "$tree"
  assert_failure
  assert_output --partial "no plugin for three.caddy"
}

@test "another plugin version in a file fails and names the file" {
  echo 'github.com/caddy-dns/two@v2.0.0' >> "$tree/README.md"
  run "$chk" "$tree"
  assert_failure
  assert_output --partial "README.md:2 names github.com/caddy-dns/two@v2.0.0"
}

@test "release notes can name an old version" {
  echo 'github.com/caddy-dns/two@v2.0.0' > "$tree/CHANGELOG.md"
  run "$chk" "$tree"
  assert_success
}

@test "a tested image pin that the README does not have fails" {
  mkdir -p "$tree/ansible/roles/reality-ingress/tests"
  pin=$(printf 'a%.0s' {1..64})
  echo "caddy_image: x@sha256:$pin" > "$tree/ansible/roles/reality-ingress/tests/dns01-vars.yml"
  echo "none" > "$tree/ansible/roles/reality-ingress/README.md"
  run "$chk" "$tree"
  assert_failure
  assert_output --partial "does not have the pin $pin"
  echo "use $pin" > "$tree/ansible/roles/reality-ingress/README.md"
  run "$chk" "$tree"
  assert_success
}
