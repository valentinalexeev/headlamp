#!/usr/bin/env bats
# Tests for the preflight of the ingress-agent role (#144) with real ansible on this machine (connection local):
# the "agent source" check against the real apps/ingress-agent, and the /v1/info gate with the env.j2 export. Ported
# from ansible/roles/ingress-agent/tests/source-check.sh and preflight-check.sh (ADR 0004).

setup_file() {
  command -v ansible-playbook > /dev/null 2>&1 || return 0
  local role
  role="$(cd "$BATS_TEST_DIRNAME/../../ansible/roles/ingress-agent" && pwd)"
  # ansible's own interpreter has PyYAML; the system python3 may not.
  local py
  py="$(head -1 "$(command -v ansible-playbook)" | sed -n 's/^#! *//p' | awk '{print $NF}')"
  case "$py" in */python*) ;; *) py=python3 ;; esac
  "$py" - "$role/tasks/preflight.yml" "$BATS_FILE_TMPDIR" << 'PY'
import sys, yaml
tasks = yaml.safe_load(open(sys.argv[1]))
out = sys.argv[2]
src = [t for t in tasks if "agent source" in t.get("name", "")]
assert len(src) >= 2, [t.get("name") for t in tasks]
gate = [t for t in tasks if t.get("name", "").startswith("Validate the public parameters")]
assert len(gate) == 1
for name, ts in (("src.yml", src), ("pre.yml", gate)):
    yaml.safe_dump([{"hosts": "localhost", "gather_facts": False, "tasks": ts}], open(out + "/" + name, "w"))
PY
  cat > "$BATS_FILE_TMPDIR/render.yml" << EOF
- hosts: localhost
  gather_facts: false
  tasks:
    - ansible.builtin.template: {src: "$role/templates/env.j2", dest: "{{ out }}"}
EOF
}

setup() {
  load ../helpers
  command -v ansible-playbook > /dev/null 2>&1 || skip "ansible-playbook is not installed"
  F="$BATS_FILE_TMPDIR"
  T="$BATS_TEST_TMPDIR"
  export ANSIBLE_NOCOLOR=1 ANSIBLE_LOCALHOST_WARNING=0 ANSIBLE_INVENTORY_UNPARSED_WARNING=0
}

play() { ansible-playbook "$F/$1" -i localhost, -c local "${@:2}"; }

# source SRC [EXTRA ARGS]: the agent source check with ingress_agent_src=SRC
source_check() { play src.yml -e "ingress_agent_src=$1" "${@:2}"; }

# a refusal names the expected layout
assert_source_refused() {
  assert_failure
  assert_output --regexp 'ingress-agent: .*cmd/ingress-agent'
}

@test "source: the real apps/ingress-agent passes, also in check mode" {
  run source_check "$REPO/apps/ingress-agent"
  assert_success
  run source_check "$REPO/apps/ingress-agent" --check
  assert_success
}

@test "source: a tree with only the old Python agent fails" {
  mkdir -p "$T/python-only/app"
  touch "$T/python-only/app/main.py"
  run source_check "$T/python-only"
  assert_source_refused
}

@test "source: go.mod without cmd/ingress-agent fails" {
  mkdir -p "$T/no-cmd"
  cp "$REPO/apps/ingress-agent/go.mod" "$T/no-cmd/"
  run source_check "$T/no-cmd"
  assert_source_refused
}

@test "source: a missing directory fails, also in check mode" {
  run source_check "$T/does-not-exist"
  assert_source_refused
  run source_check "$T/does-not-exist" --check
  assert_source_refused
}

# --- the /v1/info gate

BASE='"ingress_name":"","ingress_host":"","reality_public_key":"","reality_short_id":"","ingress_listen_port":443,"reality_sni":"{{ ingress_host }}"'
HOST='"ingress_host":"relay.example.com","reality_short_id":"0123abcd"'
ALL='"ingress_name":"ingress-1","ingress_host":"relay.example.com","reality_short_id":"0123abcd","reality_public_key":"fakeKey_-1="'

# gate VARS: the gate with the defaults overridden by VARS (JSON members without braces)
gate() { play pre.yml -e "{${BASE}${1:+,$1}}"; }

# exported VARS: how many INGRESS_ lines env.j2 renders with VARS
exported() {
  play render.yml -e "{${BASE}${1:+,$1}}" -e "out=$T/env.out" \
    -e ingress_agent_token=x -e ingress_agent_state_dir=/s -e xray_base_config=/b -e xray_config=/c -e xray_bin=/x \
    -e xray_unit=x -e xray_api=a -e xray_asset_dir=/d \
    -e '{"ingress_direct_geoip":[],"ingress_direct_geosite":[],"ingress_exit_dns":[],"ingress_egress_socks":"127.0.0.1:1055","ingress_egress_url":"https://www.gstatic.com/generate_204"}' \
    > "$T/render.log" 2>&1 || return 1
  grep -c '^INGRESS_\(NAME\|HOST\|PORT\|SNI\|PUBLIC_KEY\|SHORT_ID\)=' "$T/env.out" || true
}

# a refusal names a variable, never a value
assert_gate_refused() {
  assert_failure
  assert_output --regexp 'ingress-agent: [a-z_]* '
}

@test "gate: only the sibling role's variables (host, short id) pass and export nothing" {
  run gate "$HOST"
  assert_success
  [ "$(exported "$HOST")" = 0 ]
}

@test "gate: nothing set passes and exports nothing" {
  run gate ""
  assert_success
  [ "$(exported "")" = 0 ]
}

@test "gate: all valid passes and exports six lines" {
  run gate "$ALL"
  assert_success
  [ "$(exported "$ALL")" = 6 ]
}

@test "gate: a partial configuration fails" {
  run gate "$HOST,\"ingress_name\":\"ingress-1\""
  assert_gate_refused
  run gate "$HOST,\"reality_public_key\":\"fakeKey\""
  assert_gate_refused
  run gate '"ingress_name":"ingress-1","reality_public_key":"fakeKey","reality_short_id":"0123abcd"'
  assert_gate_refused
  run gate '"ingress_name":"ingress-1","reality_public_key":"fakeKey","ingress_host":"relay.example.com"'
  assert_gate_refused
}

@test "gate: a hostile value in any variable fails while the gate is active" {
  for bad in $'a\nb' 'a#b' 'a"b' "a'b" 'a b'; do
    esc="$(python3 -c 'import json,sys; print(json.dumps(sys.argv[1])[1:-1])' "$bad")"
    for var in ingress_name ingress_host reality_public_key reality_short_id reality_sni; do
      run gate "$ALL,\"$var\":\"$esc\""
      assert_gate_refused
    done
  done
}

@test "gate: off (no name, no public key) passes with an odd host and short id" {
  run gate '"ingress_host":"relay.example.com","reality_short_id":"AB cd"'
  assert_success
  [ "$(exported '"ingress_host":"relay.example.com","reality_short_id":"AB cd"')" = 0 ]
}
