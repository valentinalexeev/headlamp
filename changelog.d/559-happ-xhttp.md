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

Only if you turn on `xhttp` for Happ. Keep this sequence:

1. Update each front that serves `link_host`. Copy the new `enroll-paths.caddy` (`examples/compose/control`:
   `caddy/enroll-paths.caddy`, then `docker compose up -d --force-recreate edge`), or run the `reality-ingress` role on
   each bridge.
2. Update node-control. An older node-control does not start with the `xhttp` key in `clients`.
3. Open `https://<link_host>/sub/<secret>/uri-xhttp` of a test device. The status must be 200.
4. Do the steps for Happ in the node-control README.

Before a rollback to an older node-control, remove `xhttp` from the `happ` entry. The older version answers 404 to a
saved `uri-xhttp` subscription, so the people must add Happ again.
