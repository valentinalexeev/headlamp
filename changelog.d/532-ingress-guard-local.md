---
issue: 532
type: security
section: Security
status: done
title: The bridge's nftables backstop drops connections from xray to the host's own addresses
components: [reality-ingress]
---
## Summary

The `ingress_guard` backstop now drops every connection from the `xray` user to an address of the bridge itself
(`fib daddr type local`). Before, a client could reach a service that listens on all addresses through the
bridge's public IPv4 or IPv6 address. The loopback ports that xray needs stay open.
