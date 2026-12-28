---
issue: 569
type: fix
section: Fixed
status: done
title: reality-ingress with dns-01 works on a host without D-Bus
components: [reality-ingress]
---
## Summary

With `reality_acme_challenge: dns-01`, the role stopped at the check of the `Caddyfile` on a minimal Debian or Ubuntu
("Failed to connect to system scope bus"). The check does not need the D-Bus daemon now.
