#!/usr/bin/env bats
# Tests for scripts/check-headscale-pin.sh: it passes on this tree, and fails when any one pin differs, or when a
# harness, the Dockerfile or the compose example names an image other than the stock one. Ported from
# scripts/test/headscale-pin/run_tests.sh (ADR 0004).

setup() {
  load ../helpers
  T="$BATS_TEST_TMPDIR"
}

harnesses() { cd "$REPO" && grep -rl --include=e2e-docker.sh 'E2E_HEADSCALE_IMAGE:-' scripts/test; }

# copy NAME: a fresh copy of the pinned files and the check, printed as its directory.
copy() {
  local d="$T/$1"
  mkdir -p "$d"
  { printf '%s\n' HEADSCALE_VERSION scripts/check-headscale-pin.sh apps/headscale/Dockerfile examples; harnesses; } \
    > "$T/files"
  (cd "$REPO" && tar -cf - -T "$T/files") | tar -xf - -C "$d"
  echo "$d"
}

check() { bash "$1/scripts/check-headscale-pin.sh" "$1"; }

@test "the repo passes" {
  run check "$REPO"
  assert_success
}

@test "a different HEADSCALE_VERSION fails" {
  d=$(copy v)
  echo v0.0.1 > "$d/HEADSCALE_VERSION"
  run check "$d"
  assert_failure
}

@test "a version without the v prefix fails" {
  d=$(copy bad)
  echo 0.29.7 > "$d/HEADSCALE_VERSION"
  run check "$d"
  assert_failure
}

@test "a different Dockerfile default fails" {
  d=$(copy arg)
  sed -i.bak 's/^ARG HEADSCALE_VERSION=.*/ARG HEADSCALE_VERSION=v0.0.1/' "$d/apps/headscale/Dockerfile"
  run check "$d"
  assert_failure
}

@test "a Dockerfile on another image fails" {
  d=$(copy from)
  sed -i.bak 's#^FROM ghcr.io/juanfont/headscale:#FROM jauderho/headscale:#' "$d/apps/headscale/Dockerfile"
  run check "$d"
  assert_failure
}

@test "a different tag or another image in any harness fails" {
  local n=0
  while IFS= read -r f; do
    n=$((n + 1))
    d=$(copy "h$n")
    sed -i.bak 's#E2E_HEADSCALE_IMAGE:-ghcr.io/juanfont/headscale:[^}]*#E2E_HEADSCALE_IMAGE:-ghcr.io/juanfont/headscale:v0.0.1#' \
      "$d/$f"
    run check "$d"
    if [ "$status" -eq 0 ]; then
      fail "a different tag in $f passed"
    fi
    d=$(copy "o$n")
    sed -i.bak 's#E2E_HEADSCALE_IMAGE:-ghcr.io/juanfont/headscale:#E2E_HEADSCALE_IMAGE:-jauderho/headscale:#' "$d/$f"
    run check "$d"
    if [ "$status" -eq 0 ]; then
      fail "another image in $f passed"
    fi
  done < <(harnesses)
  [ "$n" -gt 0 ]
}

@test "a stray headscale tag in the examples fails" {
  d=$(copy x)
  printf '# image: jauderho/headscale:v0.0.1\n' >> "$d/examples/compose/control/compose.yaml"
  run check "$d"
  assert_failure
}
