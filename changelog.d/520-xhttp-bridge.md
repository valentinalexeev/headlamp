---
issue: 520
type: feature
section: Added
status: in-progress
title: XHTTP inbound on a bridge, for clients behind an HTTP edge
components: [reality-ingress, ingress-agent]
---
## Summary

`reality-ingress` can add an XHTTP inbound for clients that reach a bridge only through an HTTP edge. It is off by
default (`xhttp_enabled`). The edge reaches the bridge on port 443, and Caddy passes the XHTTP path to xray. The
agent adds every credential to the new inbound and publishes `xhttp` in `/v1/info`. See "XHTTP behind an HTTP edge"
in the role README.
