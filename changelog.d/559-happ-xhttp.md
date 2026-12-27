---
issue: 559
type: feature
section: Added
status: done
title: XHTTP links for Happ
components: [node-control, reality-ingress]
---
## Summary

With `"xhttp": true` in the `happ` entry of `clients` in `enroll.json`, Happ gets the new profile format `uri-xhttp`: the
`uri` list, and then one XHTTP link for each mode of each bridge with `xhttp`. The person selects an XHTTP link by hand.
The default is off, and no other app changes. See "Client apps and profile formats" in the node-control README.

## Upgrade

Only if you turn on `xhttp` for Happ:

1. First update each front that serves `link_host`. Copy the new `enroll-paths.caddy` (`examples/compose/control`:
   `caddy/enroll-paths.caddy`, then `docker compose up -d --force-recreate edge`), or run the `reality-ingress` role on
   each bridge. Then open `https://<link_host>/sub/<secret>/uri-xhttp` of a test device. The status must be 200.
2. Do the steps for Happ in the node-control README.
3. Before a rollback to an older node-control, know that it answers 404 to a saved `uri-xhttp` subscription. The
   people must then add Happ again.
