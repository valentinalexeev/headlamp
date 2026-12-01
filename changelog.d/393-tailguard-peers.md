---
issue: 393
type: feature
section: Added
status: done
breaking: false
title: node-control manages the WireGuard peers of tailguard nodes
components: [node-control, tailguard, ansible]
---
## Summary

node-control can manage the WireGuard peers of tailguard nodes (off by default: set `TAILGUARD_DB`). Each peer has an
owner, an expiry, revoke, rotate and audit entries; client keys are derived from `ENROLL_SECRET_KEY` (no private key
is stored), or the client brings its own public key. The new `tailguard-peer-agent` in the tailguard image pulls the
peer set over the tailnet (node known by WhoIs and `TAILGUARD_TAG`, approval of its server key), applies it with
`wg set`, and removes expired peers also when node-control is down. Turn it on with `COMPOSE_PROFILES=peer-agent` and
`TG_PEERS_URL`, or `tailguard_peer_agent_enabled` in the role. See "WireGuard peers of tailguard nodes" in
`apps/node-control/README.md` and "Peers from node-control" in `apps/tailguard/README.md`.
