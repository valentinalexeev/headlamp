---
issue: 528
type: feature
section: Added
status: done
title: Warn about tailnet nodes ahead of the tailscale pin
components: [node-control]
---
## Summary

The Fleet page, `/fleet.json`, `fleet-check.sh` and Attention now warn about a node on a newer tailscale minor release
than the pin, with the status `ahead`. The pinned headscale is tested only with the pinned tailscale. Personal devices
update themselves, so they can get ahead of it, as Tailscale 1.106 did with headscale v0.29.7 (#515). A later patch of
the pinned minor release is still `newer`, with no warning.
