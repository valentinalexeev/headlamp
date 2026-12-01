#!/usr/bin/env bats
# Tests for scripts/check-tailscale-pins.sh: it passes on this tree, and fails when any one pin differs. Ported from
# scripts/test/tailscale-pins/run_tests.sh (ADR 0004).

setup() {
  load ../helpers
  T="$BATS_TEST_TMPDIR"
}

# The files that hold a tailscale pin, one per line, relative to REPO.
pinned_files() {
  cd "$REPO" || return
  printf '%s\n' TAILSCALE_VERSION ansible/roles/tailscale/defaults/main.yml charts/tailnet-connector/Chart.yaml
  grep -rl --include='Dockerfile*' '^ARG TSVERSION=' apps
  grep -rlE --include=go.mod '^[[:space:]]*tailscale\.com v' apps
}

# copy NAME: a fresh copy of the pinned files and the check, printed as its directory.
copy() {
  local d="$T/$1"
  mkdir -p "$d"
  pinned_files > "$T/files"
  echo scripts/check-tailscale-pins.sh >> "$T/files"
  (cd "$REPO" && tar -cf - -T "$T/files") | tar -xf - -C "$d"
  echo "$d"
}

check() { bash "$1/scripts/check-tailscale-pins.sh" "$1"; }

@test "the repo passes" {
  run check "$REPO"
  assert_success
}

@test "a different pin in any one file fails" {
  local n=0
  while IFS= read -r f; do
    n=$((n + 1))
    d=$(copy "c$n")
    case "$f" in
    TAILSCALE_VERSION) echo 0.0.1 > "$d/$f" ;;
    *defaults/main.yml) sed -i.bak 's/^tailscale_version: .*/tailscale_version: "0.0.1"/' "$d/$f" ;;
    *Chart.yaml) sed -i.bak 's/^appVersion: .*/appVersion: "0.0.1"/' "$d/$f" ;;
    *go.mod) sed -i.bak 's/^\([[:space:]]*tailscale\.com\) v.*/\1 v0.0.1/' "$d/$f" ;;
    *) sed -i.bak 's/^ARG TSVERSION=.*/ARG TSVERSION=0.0.1/' "$d/$f" ;;
    esac
    run check "$d"
    if [ "$status" -eq 0 ]; then
      fail "a different pin in $f passed"
    fi
  done < <(pinned_files)
  [ "$n" -gt 3 ]
}

@test "a malformed TAILSCALE_VERSION fails" {
  d=$(copy bad)
  echo "1.2" > "$d/TAILSCALE_VERSION"
  run check "$d"
  assert_failure
}
