---
issue: 514
type: fix
section: Fixed
status: done
title: The compose edge starts without PATHCHECK_BLOB_PATH
components: [compose]
---
## Summary

The compose control edge failed to start without `PATHCHECK_BLOB_PATH`, with "File to import not found: pathcheck-".
Compose passes `PATHCHECK` as an empty value, not an unset one, so Caddy did not use the default `off`. The Caddyfile
now has an empty `pathcheck-` snippet too.
