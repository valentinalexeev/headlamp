---
issue: 559
type: feature
section: Added
status: done
title: XHTTP links for Happ
components: [node-control, reality-ingress]
---
## Summary

The new profile format `uri-xhttp` is the `uri` list with one XHTTP link for each mode of each bridge with `xhttp`.
Happ gets it while an approved bridge offers XHTTP. The XHTTP links are at the end of the list, and the person selects
one by hand. Without such a bridge, and for all other apps, nothing changes. See "Client apps and profile formats" in
the node-control README.

## Upgrade

Only for a site with `xhttp` on a bridge and Happ in its app list:

1. Before you update node-control, update each front that serves `link_host`. Copy the new `enroll-paths.caddy`
   (`examples/compose/control`: `caddy/enroll-paths.caddy`, then `docker compose up -d edge`), or run the
   `reality-ingress` role on each bridge. With the old file, the Happ import link from the app picker gets a 404.
2. Tell people who added Happ from the app picker to add the subscription again. Their old link has no XHTTP.
