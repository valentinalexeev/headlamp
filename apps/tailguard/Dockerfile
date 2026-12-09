# Build context: this directory (apps/tailguard). The upstream tailguard image at a pinned digest, with tailscale
# replaced by the repo pin TAILSCALE_VERSION (the official static tarball, as apps/exit-node) and the sidecar scripts
# of this directory baked in (#391), and the peer agent (#393). docker-compose.yml runs all its services from this
# image.
#   docker build --build-arg TSVERSION=$(cat ../../TAILSCALE_VERSION) -t tailguard .
ARG TSVERSION=1.106.4

FROM alpine:3.24 AS tailscale
ARG TSVERSION
ARG TARGETARCH
WORKDIR /app
RUN wget -q "https://pkgs.tailscale.com/stable/tailscale_${TSVERSION}_${TARGETARCH}.tgz" \
  && tar xzf "tailscale_${TSVERSION}_${TARGETARCH}.tgz" --strip-components=1

# The peer agent (#393): pulls the WireGuard peers of this node from node-control. Static, standard library only.
FROM golang:1.27.4-alpine AS peer-agent
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/tailguard-peer-agent ./cmd/peer-agent

# Upstream: https://github.com/juhovh/tailguard (digest of its latest image on 2026-11-26). Bump the digest by hand, then
# run the image test (make test-tailguard).
FROM ghcr.io/juhovh/tailguard@sha256:51f5406131eef1fd213a0fb5e5e5aeb1232ae2719920f261217459be27eae02b
ARG TSVERSION
# Replace the binaries where the upstream image has them, so its entrypoint runs the pinned version. rm first: one of
# them can be a link to the other. The build fails if a binary is missing or the version is not the pin. The binaries
# come in through a bind mount, not a COPY to /tmp and an rm: a deleted path leaves a whiteout file in the layer, and
# the docker engine inside the Ansible OS matrix host cannot extract it ("failed to convert whiteout file").
RUN --mount=type=bind,from=tailscale,source=/app,target=/mnt/ts \
  set -e; \
  for b in tailscale tailscaled; do \
    p=$(command -v "$b") || { echo "upstream image has no $b on PATH" >&2; exit 1; }; \
    rm -f "$p"; cp "/mnt/ts/$b" "$p"; chmod 0755 "$p"; \
  done; \
  tailscale version | head -n1 | grep -qx "$TSVERSION"; \
  tailscaled --version | head -n1 | grep -qx "$TSVERSION"
COPY route-health.sh track-exit-node.sh verify.sh /usr/local/bin/
COPY --from=peer-agent /out/tailguard-peer-agent /usr/local/bin/tailguard-peer-agent
# Ubuntu 24.04 and later ship an AppArmor profile for /usr/bin/wg-quick. It applies to a process at that path in a
# container that the host runs unconfined (a privileged container, or the engine inside it), and it does not allow
# the busybox readlink of this Alpine image: "readlink: Permission denied", and the container restarts. AppArmor
# matches the resolved path, so the script moves out of /usr/bin and a link keeps the old name.
RUN mkdir -p /usr/local/libexec \
  && mv /usr/bin/wg-quick /usr/local/libexec/wg-quick \
  && ln -s /usr/local/libexec/wg-quick /usr/bin/wg-quick
# Unsets an empty TG_WEBUI_PORT before the upstream entrypoint, which exits on it (see entrypoint.sh).
COPY --chmod=0755 entrypoint.sh /usr/local/bin/headlamp-entrypoint.sh
ENTRYPOINT ["/usr/local/bin/headlamp-entrypoint.sh"]
