#!/usr/bin/env bats
# Tests for scripts/fly-snapshot.sh and the snapshot step of scripts/deploy-fly.sh (#197). A fake flyctl keeps the
# volumes and snapshots in files and records each deploy. No Fly, no network. Ported from
# scripts/test/fly-snapshot/run_tests.sh (ADR 0004).

bats_require_minimum_version 1.5.0

setup_file() {
  load ../helpers
  load ../site_helpers
  # One site repo for the deploy tests: copying the checkout takes seconds.
  site_git_env
  copy_checkout "$BATS_FILE_TMPDIR/core"
  local site="$BATS_FILE_TMPDIR/site"
  new_site "$BATS_FILE_TMPDIR/core" "$site"
  mkdir -p "$site/fly/headscale" "$site/fly/node-control"
  printf 'app = "my-hs"\n' > "$site/fly/headscale/fly.toml"
  echo '{}' > "$site/fly/node-control/nodes.json"
  git -C "$site" add -A
  git -C "$site" commit -qm site
}

setup() {
  load ../helpers
  load ../site_helpers
  site_git_env
  command -v jq > /dev/null || skip "needs jq"
  T="$BATS_TEST_TMPDIR"
  FS="$T/fs"
  # The fake flyctl. State: $FS/vols.json (the volumes), $FS/snaps (one "id status created_at" per line).
  # FAKE_SNAP: ok (ready on the 2nd list), fail (create fails), stuck (never ready), bad (status failed).
  cat > "$T/flyctl" <<'EOF'
#!/bin/sh
FS="$FAKE_FLY_STATE"
case "$1 $2 ${3:-}" in
  "volumes list "*) cat "$FS/vols.json" ;;
  "volumes snapshots list") n=$(cat "$FS/polls" 2>/dev/null || echo 0); echo $((n + 1)) > "$FS/polls"
    if [ -f "$FS/pending" ] && [ "$n" -ge 1 ]; then
      case "$FAKE_SNAP" in ok) sed -i.b 's/ creating / created /' "$FS/snaps" ;; bad) sed -i.b 's/ creating / failed /' "$FS/snaps" ;; esac
    fi
    awk 'BEGIN{printf "["} {printf "%s{\"id\":\"%s\",\"status\":\"%s\",\"created_at\":\"%s\"}", (NR>1?",":""), $1, $2, $3} END{print "]"}' "$FS/snaps" ;;
  "volumes snapshots create")
    [ "$FAKE_SNAP" = fail ] && { echo "Error: boom" >&2; exit 1; }
    echo "vs_new creating 2026-11-09T10:00:00Z" >> "$FS/snaps"; : > "$FS/pending"; echo "0" > "$FS/polls"
    echo "Scheduled to snapshot volume $4" ;;
  "deploy "*) echo "deployed $*" >> "$FS/deploys" ;;
  *) echo "fake flyctl: $*" >&2; exit 2 ;;
esac
EOF
  chmod +x "$T/flyctl"
  export FLYCTL="$T/flyctl" FAKE_FLY_STATE="$FS" SNAPSHOT_POLL=0 SNAPSHOT_TIMEOUT=3
  mkdir -p "$FS"
  echo '[{"id":"vol_1","name":"headscale_data","state":"created"}]' > "$FS/vols.json"
  echo "vs_old created 2026-11-01T03:00:00Z" > "$FS/snaps"
}

snap() { "$REPO/scripts/fly-snapshot.sh" "$@"; }
dep() { (cd "$BATS_FILE_TMPDIR/site" && vendor/headlamp/scripts/deploy-fly.sh "$@"); }
snaps() { wc -l < "$FS/snaps" | tr -d ' '; }

@test "a new snapshot: it waits until the snapshot is created and prints its ID" {
  FAKE_SNAP=ok run --separate-stderr snap my-hs
  assert_success
  assert_output vs_new
}

@test "a failed create fails" {
  FAKE_SNAP=fail run snap my-hs
  assert_failure
}

@test "a snapshot that is never ready times out and fails" {
  FAKE_SNAP=stuck run snap my-hs
  assert_failure
  assert_output --partial "no ready snapshot"
}

@test "a snapshot with the status failed fails" {
  FAKE_SNAP=bad run snap my-hs
  assert_failure
  assert_output --partial "failed"
}

@test "two volumes and no name are refused, a name picks the volume" {
  echo '[{"id":"vol_1","name":"a"},{"id":"vol_2","name":"b"}]' > "$FS/vols.json"
  FAKE_SNAP=ok run snap my-hs
  assert_failure
  assert_output --partial "has 2 volumes"
  FAKE_SNAP=ok run --separate-stderr snap my-hs b
  assert_success
  assert_output vs_new
}

@test "a headscale deploy makes a new snapshot first, then deploys" {
  FAKE_SNAP=ok run dep headscale
  assert_success
  grep -q "^deployed deploy" "$FS/deploys"
  grep -q " created " "$FS/snaps"
  assert_equal "$(snaps)" 2
}

@test "a failed snapshot stops the deploy and leaves the submodule clean" {
  FAKE_SNAP=fail run dep headscale
  assert_failure
  [ ! -e "$FS/deploys" ]
  assert_equal "$(git -C "$BATS_FILE_TMPDIR/site/vendor/headlamp" status --porcelain)" ""
}

@test "NO_SNAPSHOT=1 deploys with no snapshot" {
  FAKE_SNAP=fail NO_SNAPSHOT=1 run dep headscale
  assert_success
  grep -q "^deployed" "$FS/deploys"
  assert_equal "$(snaps)" 1
}

@test "node-control is not in SNAPSHOT_APPS and needs no snapshot" {
  FAKE_SNAP=fail run dep node-control
  assert_success
  grep -q "^deployed" "$FS/deploys"
}

@test "SNAPSHOT_APPS=node-control makes node-control need a snapshot" {
  FAKE_SNAP=fail SNAPSHOT_APPS="node-control" run dep node-control
  assert_failure
}

@test "a dry run says that a snapshot comes first" {
  run dep --dry-run headscale
  assert_output --partial "first a volume snapshot"
}

@test "a fly.toml with no app name is refused and not deployed" {
  local toml="$BATS_FILE_TMPDIR/site/fly/headscale/fly.toml"
  cp "$toml" "$T/fly.toml"
  printf 'primary_region = "x"\n' > "$toml"
  FAKE_SNAP=ok run dep headscale
  cp "$T/fly.toml" "$toml"
  assert_failure
  assert_output --partial 'no app = '
  [ ! -e "$FS/deploys" ]
}
