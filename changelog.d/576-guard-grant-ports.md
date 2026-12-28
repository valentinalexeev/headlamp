---
issue: 576
type: fix
section: Fixed
status: done
title: The kernel backstop lets xray reach the tailnet grant groups
components: [reality-ingress]
---
## Summary

With `tailnet_access: grants`, the `ingress-guard` nftables rules dropped the connections of xray to the SOCKS ports of
`socks_grant_groups`, so no client with a grant reached a tailnet target. The rules now accept one port for each group.
The preflight refuses group ports that include a loopback port of `socks_listen`, `xray_api_listen`, `xhttp_listen`,
`reality_dest` or `enroll_upstream`.

## Upgrade

If a bridge uses `socks_grant_groups`, run the `reality-ingress` role on it. Remove a manual `nft` rule for these ports.
