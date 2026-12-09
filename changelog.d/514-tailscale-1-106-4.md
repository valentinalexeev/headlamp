---
issue: 514
type: task
section: Changed
status: done
title: Tailscale pin 1.106.4
components: [exit-node, node-control, funnel-ingress, tailnet-connector, tailguard, ansible]
---
## Summary

The tailscale pin `TAILSCALE_VERSION` is now `1.106.4` (was `1.104.7`). The exit-node, node-control, funnel-ingress,
funnel-sidecar, tailnet-connector and tailguard images use this version. So do the `tailscale.com` Go module, the
Ansible `tailscale` role default and the `tailnet-connector` chart `appVersion`. The e2e harnesses run
`tailscale/tailscale:v1.106.4` clients.

## Upgrade

Deploy headscale v0.29.8 first (#515). With an older headscale, Tailscale 1.106 nodes cannot reach older peers. Then
set the site `TAILSCALE_VERSION` file to `1.106.4` and run `make bump-tailscale-version VERSION=1.106.4`.
