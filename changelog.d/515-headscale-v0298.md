---
issue: 515
type: fix
section: Fixed
status: done
breaking: false
title: headscale v0.29.8, so Tailscale 1.106 clients reach older peers
components: [headscale]
---
## Summary

The headscale image now uses headscale v0.29.8 (was v0.29.7). With v0.29.7, Tailscale 1.106 clients could not reach
older peers. `tailscale ping` answered, but `tailscale ping --tsmp` and all traffic timed out. The server gave each
peer the capability version of the wrong node, so the client started a handshake the peer does not answer
(juanfont/headscale#3813). The e2e harnesses run v0.29.8 too.

## Upgrade

- Deploy the new headscale image **before** any node or client gets Tailscale 1.106. Clients update on their own, so
  do it now. Take a volume snapshot first, as for every headscale upgrade.
- Until you can deploy this release, build headscale with `--build-arg HEADSCALE_VERSION=v0.29.8`, or keep every node
  and client on Tailscale 1.104.
