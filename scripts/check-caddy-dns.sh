#!/usr/bin/env bash
# #568: one source for the Caddy DNS-01 providers.
# 1. The provider files live in ansible/roles/reality-ingress/files/caddy-dns/. The compose example keeps identical
#    copies (caddy/dns/), because a site copies that directory. Fail when a copy differs or is missing.
# 2. The plugin versions live in .github/components.json (the caddy-dns image). Fail when another file names another
#    version of a github.com/caddy-dns/ plugin.
# 3. The pins of the caddy-dns image in the role README are the ones that CI installs (tests/dns01-vars.yml, #569).
# usage: check-caddy-dns.sh [ROOT]
set -euo pipefail
cd "${1:-$(dirname "$0")/..}"
from=ansible/roles/reality-ingress/files/caddy-dns
copy=examples/compose/control/caddy/dns
rc=0
pins=$(jq -r '.[] | select(.image == "caddy-dns") | .args.DNS_PLUGINS' .github/components.json | tr ' ' '\n')
[ -n "$pins" ] || { echo "ERROR: no caddy-dns image with DNS_PLUGINS in .github/components.json" >&2; exit 1; }

for f in "$from"/*.caddy; do
  name=$(basename "$f")
  if ! cmp -s "$f" "$copy/$name"; then
    echo "ERROR: $copy/$name differs from $f. Copy it: cp $f $copy/$name" >&2; rc=1
  fi
  if ! grep -q "^github.com/caddy-dns/${name%.caddy}@" <<<"$pins"; then
    echo "ERROR: the caddy-dns image has no plugin for $name" >&2; rc=1
  fi
done

# Release notes keep the versions of their time; the tests of this script use made-up plugins.
while IFS=: read -r file line ref; do
  if ! grep -qxF "$ref" <<<"$pins"; then
    echo "ERROR: $file:$line names $ref; .github/components.json has: $(grep "^${ref%@*}@" <<<"$pins" || echo none)" >&2; rc=1
  fi
done < <(grep -rnoIE 'github\.com/caddy-dns/[a-z0-9]+@v[0-9][0-9.]*[0-9]' --exclude-dir=.git --exclude-dir=changelog.d \
  --exclude=CHANGELOG.md --exclude=UPGRADING.md --exclude=check-caddy-dns.bats . || true)
role=ansible/roles/reality-ingress
if [ -f "$role/tests/dns01-vars.yml" ]; then
  while read -r pin; do
    if ! grep -qF "$pin" "$role/README.md"; then
      echo "ERROR: $role/README.md does not have the pin $pin of $role/tests/dns01-vars.yml" >&2; rc=1
    fi
  done < <(grep -oE '[0-9a-f]{64}' "$role/tests/dns01-vars.yml")
fi
[ "$rc" = 0 ] && echo "caddy dns: OK"
exit "$rc"
