#!/usr/bin/env bats
# Tests that the exit-node-vm/selectel wrapper (#101) keeps existing state: a root stack that applied the old selectel
# module plans no create or destroy after it switches to the wrapper, because of the moved blocks. Ported from
# scripts/test/selectel-wrapper/run_tests.sh (ADR 0004).
#
# BASE is the commit that still has the old module: $SELECTEL_WRAPPER_BASE, by default the parent of the rename
# (1c36d49^). A shallow clone (CI) fetches that one commit; the tests skip when it cannot be had. The terraform cases
# use Terraform's mock provider (terraform test, >= 1.7), so no cloud account is needed, but they fetch the provider
# from the registry: they run only with SELECTEL_WRAPPER_TF=1 (`make test-selectel-wrapper` sets it).

bats_require_minimum_version 1.5.0

setup() {
  load ../helpers
  base=${SELECTEL_WRAPPER_BASE:-3814c51bc1ca18e723d743e57ebb0ac407123795}
  if ! git -C "$REPO" cat-file -e "$base:terraform/modules/exit-node-vm/selectel/main.tf" 2> /dev/null \
    && [ "$(git -C "$REPO" rev-parse --is-shallow-repository 2> /dev/null)" = true ]; then
    git -C "$REPO" fetch -q --depth=1 origin "$base" 2> /dev/null || true
  fi
  git -C "$REPO" cat-file -e "$base:terraform/modules/exit-node-vm/selectel/main.tf" 2> /dev/null \
    || skip "the base commit $base is not in this clone"
  tmp="$BATS_TEST_TMPDIR"
  mkdir -p "$tmp/old/templates" "$tmp/stack/tests"
  local f
  for f in main.tf outputs.tf variables.tf versions.tf templates/cloud-init.yaml.tmpl; do
    git -C "$REPO" show "$base:terraform/modules/exit-node-vm/selectel/$f" > "$tmp/old/$f"
  done
  cp -R "$REPO/terraform/modules/exit-node-vm/openstack" "$tmp/openstack"
  cp -R "$REPO/terraform/modules/exit-node-vm/selectel" "$tmp/selectel"
}

needs_tf() {
  [ "${SELECTEL_WRAPPER_TF:-}" = 1 ] || skip "set SELECTEL_WRAPPER_TF=1 (needs terraform and the provider registry)"
  command -v terraform > /dev/null 2>&1 || skip "terraform is not installed"
}

# stack SOURCE: a root stack that uses the module at SOURCE
stack() {
  cat > "$tmp/stack/main.tf" << EOF
terraform {
  required_providers {
    openstack = { source = "terraform-provider-openstack/openstack", version = "~> 3.4" }
  }
}
module "node" {
  source            = "$1"
  name              = "node-b"
  availability_zone = "zone-a"
  flavor_id         = "1011"
  volume_type       = "fast.zone-a"
  ssh_public_key    = "ssh-ed25519 AAAAexample example"
}
EOF
}

# tftest COMMAND: one terraform test run of the stack with the mock provider
tftest() {
  cat > "$tmp/stack/tests/a.tftest.hcl" << EOF
mock_provider "openstack" {
  mock_data "openstack_images_image_v2" { defaults = { id = "img-1" } }
  mock_data "openstack_networking_network_v2" { defaults = { id = "net-ext", name = "external-network" } }
}
run "step" {
  command = $1
}
EOF
  run terraform -chdir="$tmp/stack" init -input=false -no-color
  assert_success
  run terraform -chdir="$tmp/stack" test -no-color
  assert_success
}

# names KIND FILE: the sorted names of the KIND blocks (output, variable) in FILE
names() { sed -n "s/^$1 \"\\(.*\\)\".*/\\1/p" "$2" | sort; }

@test "every resource of the old module is the from of exactly one moved block" {
  old=$(grep -E '^resource ' "$tmp/old/main.tf" | sed -E 's/^resource "([^"]+)" "([^"]+)".*/\1.\2/' | sort)
  moved=$(grep -A1 '^moved' "$tmp/selectel/main.tf" | sed -n 's/^ *from *= *//p' | sort)
  [ -n "$old" ]
  assert_equal "$moved" "$old"
}

@test "the wrapper keeps every input and output of the old module" {
  # new optional inputs and outputs are allowed (#235)
  run comm -23 <(names output "$tmp/old/outputs.tf") <(names output "$tmp/selectel/outputs.tf")
  assert_success
  assert_output ""
  run comm -23 <(names variable "$tmp/old/variables.tf") <(names variable "$tmp/selectel/variables.tf")
  assert_success
  assert_output ""
}

@test "the old module applies with the mock provider" {
  needs_tf
  stack ../old
  tftest apply
}

@test "the wrapper plans with the old inputs" {
  needs_tf
  stack ../selectel
  tftest plan
}
