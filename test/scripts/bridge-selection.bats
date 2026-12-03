#!/usr/bin/env bats
# Tests for scripts/bridge-selection.sh. No network: curl is the fake in bridge-selection/bin; jq is real. Ported from
# scripts/test/bridge-selection/run.sh (ADR 0004).

setup() {
  load ../helpers
  command -v jq > /dev/null 2>&1 || skip "jq is not installed"
  script="$REPO/scripts/bridge-selection.sh"
  export T="$BATS_TEST_TMPDIR"
  export PATH="$REPO/test/scripts/bridge-selection/bin:$PATH" NODE_CONTROL_URL=http://node-control.example.test/
  f="$T/enroll.json"
  enroll
}

enroll() {
  cat > "$f" << 'E'
{
  "link_host": "link.example.invalid",
  "urltest": {"tolerance": 80},
  "ingresses": [
    {"name": "ingress-1", "group": "group-a", "host": "ingress-1.example.invalid", "public_key": "PK1", "short_id": "aa", "uuids": "base"},
    {"name": "ingress-2", "host": "ingress-2.example.invalid", "public_key": "PK2", "short_id": "bb", "port": 8443, "uuids": "derived"},
    {"name": "ingress-3", "group": "group-b", "host": "ingress-3.example.invalid", "public_key": "PK3", "short_id": "cc", "uuids": "derived"}
  ]
}
E
}

# export_body BODY [STATUS]: what the fake console answers
export_body() {
  printf '%s' "$1" > "$T/export.body"
  echo "${2:-200}" > "$T/export.status"
}

selection() { sh "$script" "$@"; }

@test "pull writes the console values and keeps every other key" {
  export_body '{"urltest":{"tolerance":300,"interval":"5m"},"order":["ingress-2","ingress-1","ingress-3"],"groups":{"ingress-1":"","ingress-2":"group-b","ingress-3":"group-b"},"drained":["ingress-3"]}'
  run selection pull --file "$f"
  assert_success
  assert_output --partial "drains bridge ingress-3"
  [ "$(jq -c .urltest "$f")" = '{"tolerance":300,"interval":"5m"}' ]
  [ "$(jq -r '[.ingresses[].name]|join(",")' "$f")" = "ingress-2,ingress-1,ingress-3" ]
  # an empty group is removed, a group is set
  [ "$(jq -r '.ingresses[1] | has("group")' "$f")" = false ]
  [ "$(jq -r '.ingresses[0].group' "$f")" = group-b ]
  # bridge keys and top-level keys are kept, and so is a drained bridge
  [ "$(jq -c '.ingresses[0] | [.port, .public_key, .host]' "$f")" = '[8443,"PK2","ingress-2.example.invalid"]' ]
  [ "$(jq -r .link_host "$f")" = link.example.invalid ]
  [ "$(jq -r '.ingresses|length' "$f")" = 3 ]
  grep -qx "http://node-control.example.test/enroll/selection/export" "$T/calls"
}

@test "diff: no difference exits 0; a different console value exits 1 and keeps the file" {
  export_body '{"urltest":{"tolerance":300,"interval":"5m"},"order":["ingress-2","ingress-1","ingress-3"],"groups":{"ingress-1":"","ingress-2":"group-b","ingress-3":"group-b"},"drained":["ingress-3"]}'
  selection pull --file "$f" 2> /dev/null
  run selection diff --file "$f"
  assert_success
  export_body '{"urltest":{},"order":["ingress-2","ingress-1","ingress-3"],"groups":{},"drained":[]}'
  cp "$f" "$T/before"
  run selection diff --file "$f"
  assert_failure 1
  cmp -s "$f" "$T/before"
}

@test "all defaults: the urltest object goes away" {
  export_body '{"urltest":{},"order":["ingress-2","ingress-1","ingress-3"],"groups":{},"drained":[]}'
  run selection pull --file "$f"
  assert_success
  [ "$(jq -r 'has("urltest")' "$f")" = false ]
}

@test "a bridge the console does not know stays, at the end" {
  export_body '{"urltest":{"tolerance":80},"order":["ingress-3"],"groups":{"ingress-3":"group-b"},"drained":[]}'
  run selection pull --file "$f"
  assert_success
  [ "$(jq -r '[.ingresses[].name]|join(",")' "$f")" = "ingress-3,ingress-1,ingress-2" ]
}

@test "console errors exit 3 and leave the file as it is" {
  cp "$f" "$T/before"
  export_body '{}' 404
  run selection pull --file "$f"
  assert_failure 3
  assert_output --partial "console is off"
  export_body '{}' 403
  run selection pull --file "$f"
  assert_failure 3
  export_body '{"urltest":[]}' 200
  run selection pull --file "$f"
  assert_failure 3
  touch "$T/fail"
  run selection pull --file "$f"
  assert_failure 3
  cmp -s "$f" "$T/before"
}

@test "usage errors exit 2: a missing or legacy file, an unknown command, no NODE_CONTROL_URL" {
  run selection pull --file "$T/missing.json"
  assert_failure 2
  echo '{"host":"x"}' > "$T/legacy.json"
  run selection pull --file "$T/legacy.json"
  assert_failure 2
  run selection push
  assert_failure 2
  NODE_CONTROL_URL='' run selection pull --file "$f"
  assert_failure 2
}
