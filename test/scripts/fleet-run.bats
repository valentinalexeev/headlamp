#!/usr/bin/env bats
# Tests for scripts/fleet-run.sh (#199) with a real ansible and no containers: "good" runs locally, "dead" is an
# address in TEST-NET-1 that never answers, and "bad" is local but its task fails. Ported from
# scripts/test/fleet-run/run_tests.sh (ADR 0004). The tests run in order in one work dir: the retry test reads the
# pending file of the first run. Needs ansible-playbook, or it skips.

setup_file() {
  command -v ansible-playbook > /dev/null || return 0
  W="$BATS_FILE_TMPDIR/w"
  mkdir -p "$W/inventory"
  local py
  py="$(command -v python3)"
  cat > "$W/inventory/hosts.yml" <<EOF
all:
  vars: { ansible_python_interpreter: "$py" }
  children:
    exit_nodes_vm:
      hosts:
        good:  { ansible_connection: local }
        good2: { ansible_connection: local }
        bad:   { ansible_connection: local, must_fail: true }
        dead:  { ansible_host: 192.0.2.10, ansible_user: nobody, ansible_ssh_common_args: "-o ConnectTimeout=3" }
EOF
  cat > "$W/play.yml" <<'EOF'
- hosts: exit_nodes_vm
  gather_facts: false
  tasks:
    - ansible.builtin.fail: { msg: "boom" }
      when: must_fail | default(false)
    - ansible.builtin.copy: { content: "x", dest: "{{ playbook_dir }}/ran-{{ inventory_hostname }}" }
      delegate_to: localhost
EOF
}

setup() {
  load ../helpers
  command -v ansible-playbook > /dev/null || skip "needs ansible-playbook"
  W="$BATS_FILE_TMPDIR/w"
  cd "$W" || return
}

fr() { PROBE_TIMEOUT=3 "$REPO/scripts/fleet-run.sh" play.yml; }
ran() { ls ran-* 2> /dev/null | tr '\n' ' '; }

@test "a run with a dead and a failing host: exit 2, done and pending lists, the others ran" {
  start=$(date +%s)
  run fr
  took=$(($(date +%s) - start))
  assert_failure 2
  assert_line "done: good good2"
  assert_line --regexp '^pending: dead \(unreachable'
  assert_line --regexp '^pending: bad \(a task failed'
  # bad fails before its copy task, so only good and good2 ran it; dead was not reached.
  assert_equal "$(ran)" "ran-good ran-good2 "
  # A dead node does not block the run.
  [ "$took" -lt 60 ] || fail "took ${took}s"
  assert_equal "$(sort .fleet-pending | cut -d' ' -f1 | tr '\n' ' ')" "bad dead "
}

@test "ONLY_PENDING=1 after the nodes are back runs only the pending hosts" {
  rm -f ran-*
  sed -i.b 's/must_fail: true/must_fail: false/; s/192.0.2.10, ansible_user: nobody, ansible_ssh_common_args: "-o ConnectTimeout=3"/127.0.0.1, ansible_connection: local/' \
    inventory/hosts.yml
  ONLY_PENDING=1 run fr
  assert_success
  assert_equal "$(ran)" "ran-bad ran-dead "
  [ ! -e .fleet-pending ]
}

@test "EXCLUDE lists the excluded hosts as pending and runs the others" {
  EXCLUDE=good2,bad run fr
  assert_failure 2
  assert_line "pending: good2 (excluded)"
  assert_line "pending: bad (excluded)"
  assert_line "done: dead good"
}

@test "no playbook: exit 1" {
  run "$REPO/scripts/fleet-run.sh" nope.yml
  assert_failure 1
}

# "Done when" of #199: make bump-tailscale-version with one node down finishes for the others and lists it. A site
# repo with headlamp as the submodule. The test play replaces the bump playbook (the tailscale role needs a real host).
@test "make bump-tailscale-version with a node down finishes for the others and writes the pin" {
  load ../site_helpers
  site_git_env
  core="$BATS_TEST_TMPDIR/core"
  copy_checkout "$core"
  cp "$W/play.yml" "$core/ansible/playbooks/bump-tailscale-version.yml"
  git -C "$core" commit -qam play
  site="$BATS_TEST_TMPDIR/site"
  new_site "$core" "$site"
  cd "$site" || return
  mkdir -p ansible
  cp -R "$W/inventory" ansible/
  sed -i.b 's/127.0.0.1, ansible_connection: local/192.0.2.10, ansible_ssh_common_args: "-o ConnectTimeout=3"/' \
    ansible/inventory/hosts.yml
  printf 'H := vendor/headlamp\ninclude $(H)/mk/site.mk\n' > Makefile
  echo 1.104.5 > TAILSCALE_VERSION
  git add -A
  git commit -qm site
  PROBE_TIMEOUT=3 run make -s bump-tailscale-version VERSION=1.104.6 FLY_EXIT_NODE=0
  assert_success
  assert_line --regexp '^pending: dead \(unreachable'
  assert_line --regexp '^done: .*good'
  assert_equal "$(cat TAILSCALE_VERSION)" 1.104.6
}
