---
issue: 568
type: feature
section: Added
status: done
title: A bridge can get its certificate with ACME DNS-01
components: [reality-ingress, compose, ci]
---
## Summary

For a bridge whose port 80 the CA cannot reach: set `reality_acme_challenge: dns-01`, `reality_acme_dns_provider`
(`googleclouddns`, `route53`, `cloudflare` or `rfc2136`) and `reality_acme_dns_env`, and take Caddy from the new
`caddy-dns` image. The default stays `http-01`, and a bridge without the new variables keeps the same configuration.
The bridge and the compose edge share the provider files. See "ACME DNS-01" in the `reality-ingress` README.

## Upgrade

No action is required. On the compose edge with Cloudflare DNS-01, a token that starts with `cfut_` or `cfat_` needs
`github.com/caddy-dns/cloudflare@v0.2.4` in `EDGE_DNS_PLUGINS`; then run `docker compose build edge`.
