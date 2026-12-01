# Shared setup for the bats tests that need a site repo (ADR 0004): a copy of this checkout as a plain git repo
# with one commit, vendored into a throwaway site repo as the submodule vendor/headlamp. Load it with
# `load ../site_helpers` after `load ../helpers`. No network.

# site_git_env: a git identity and no user config, so that commits work on any machine and in CI.
site_git_env() {
  export GIT_CONFIG_GLOBAL=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com \
    GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
}

# copy_checkout DIR: the working tree of this checkout (tracked and untracked, not ignored) in DIR as a new repo with
# one commit. Uncommitted changes are tested too.
copy_checkout() {
  local core="$1"
  mkdir -p "$core"
  (cd "$REPO" && git ls-files -co --exclude-standard -z \
    | while IFS= read -r -d '' f; do [ -f "$f" ] && printf '%s\0' "$f"; done \
    | tar --null -T - -cf -) | tar -xf - -C "$core"
  [ -d "$core/apps" ] && [ -f "$core/mk/site.mk" ] || {
    echo "the copy of the checkout is incomplete" >&2
    return 1
  }
  git -C "$core" init -q
  git -C "$core" add -A
  git -C "$core" commit -qm core
}

# new_site CORE DIR: a new site repo in DIR with CORE as the submodule vendor/headlamp. The caller adds its files and
# commits.
new_site() {
  local core="$1" site="$2"
  mkdir -p "$site"
  git -C "$site" init -q
  git -C "$site" -c protocol.file.allow=always submodule -q add "$core" vendor/headlamp
  [ -f "$site/vendor/headlamp/VERSION" ] || {
    echo "the submodule is empty" >&2
    return 1
  }
}
