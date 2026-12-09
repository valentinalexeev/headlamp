---
issue: 520
type: feature
section: Added
status: done
title: XHTTP inbound on a bridge, for clients behind an HTTP edge
components: [reality-ingress, ingress-agent, node-control]
---
## Summary

`reality-ingress` can add an XHTTP inbound for clients that reach a bridge only through an HTTP edge. It is off by
default (`xhttp_enabled`). The edge reaches the bridge on port 443, and Caddy passes the XHTTP path to xray. The
agent adds every credential to the new inbound and publishes `xhttp` in `/v1/info`. See "XHTTP behind an HTTP edge"
in the role README.

`node-control` reads the `xhttp` key of a bridge and offers it in Clash profiles only, as a fallback after the direct
bridge.

## Upgrade

To use XHTTP, set `xhttp_enabled` on the bridge and point the HTTP edge at it on port 443. Then set
`XHTTP_ENC_<NAME>` on node-control to the client half of the VLESS Encryption pair. Without it, profiles leave XHTTP out.
