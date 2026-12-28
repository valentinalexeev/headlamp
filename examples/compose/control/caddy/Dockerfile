# The TLS edge: the official Caddy image, plus the DNS plugins named in DNS_PLUGINS.
#
# Caddy gets its certificates from Let's Encrypt. Fixed public names (headscale, enrolment) use HTTP-01 on port 80 and
# need no plugin, on any host and any cloud. Only the funnel wildcards (*.<namespace>.<domain>) need DNS-01, and so a
# plugin for the DNS provider of that domain. See the README, "The edge and its certificates".
#
# DNS_PLUGINS is a space-separated list of Go modules. Empty (the default) builds the plain official Caddy binary.
#   github.com/caddy-dns/route53@v1.6.0      Route 53 (AWS)
#   github.com/caddy-dns/cloudflare@v0.2.4   Cloudflare
#   github.com/caddy-dns/googleclouddns@v1.1.0   Google Cloud DNS
#   github.com/caddy-dns/rfc2136@v1.0.0      any DNS server that accepts RFC 2136 updates (BIND, PowerDNS, Knot)
# Pin the versions; rebuild to upgrade. CI builds the caddy-dns image (all four plugins, for bridges, #568) from this
# file; scripts/check-caddy-dns.sh keeps the versions here equal to .github/components.json.
ARG CADDY_VERSION=2.11.9
# The build stage runs on the native platform and cross-compiles: a Go build under emulation takes very long.
FROM --platform=$BUILDPLATFORM caddy:${CADDY_VERSION}-builder AS build
ARG DNS_PLUGINS=""
ARG TARGETOS TARGETARCH
RUN set -e; args=""; for m in $DNS_PLUGINS; do args="$args --with $m"; done; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH xcaddy build --output /out/caddy $args

FROM caddy:${CADDY_VERSION}
COPY --from=build /out/caddy /usr/bin/caddy
