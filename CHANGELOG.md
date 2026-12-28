# Changelog

Notable changes, per [Keep a Changelog](https://keepachangelog.com). Versions follow [VERSIONING.md](VERSIONING.md).

## 0.24.1 - 2026-12-28

### Changed

- reality-ingress, ci (#569): **The reality-ingress manual has the pins of the caddy-dns image.** "ACME DNS-01" in the `reality-ingress` README gives the digest and the two `sha256` values of `caddy-dns` 0.24.0.

### Fixed

- reality-ingress (#569): **reality-ingress with dns-01 works on a host without D-Bus.** With `reality_acme_challenge: dns-01`, the role stopped at the check of the `Caddyfile` on a minimal Debian or Ubuntu
  ("Failed to connect to system scope bus"). The check does not need the D-Bus daemon now.

## 0.24.0 - 2026-12-28

### Added

- reality-ingress, compose, ci (#568): **A bridge can get its certificate with ACME DNS-01.** For a bridge whose port 80 the CA cannot reach: set `reality_acme_challenge: dns-01`, `reality_acme_dns_provider`
  (`googleclouddns`, `route53`, `cloudflare` or `rfc2136`) and `reality_acme_dns_env`, and take Caddy from the new
  `caddy-dns` image. The default stays `http-01`, and a bridge without the new variables keeps the same configuration.
  The bridge and the compose edge share the provider files. See "ACME DNS-01" in the `reality-ingress` README.
  `dns-01` is tested with a test CA, not yet on a real bridge: try it on one bridge first.

## 0.23.2 - 2026-12-27

### Changed

- node-control, gateway-controller (#566): **Go module updates.** node-control uses newer AWS SDK modules and `smithy-go` 1.32.1. gateway-controller uses `controller-runtime` 0.25.3,
  `gateway-api` 1.7.1 and `k8s.io/*` 0.37.4.

### Fixed

- tailguard, ansible (#566): **The default tailguard image has the peer agent.** The role `tailguard` (`tailguard_image`) and `apps/tailguard/docker-compose.yml` use the image 0.23.1 (was 0.22.0). The
  image 0.22.0 has no peer agent, so `tailguard_peer_agent_enabled` and `COMPOSE_PROFILES=peer-agent` did not work with it.

## 0.23.1 - 2026-12-27

### Changed

- node-control, reality-ingress (#559): **XHTTP links for Happ.** With `"xhttp": true` in the `happ` entry of `clients` in `enroll.json`, Happ gets the new profile format `uri-xhttp`: the
  `uri` list, and then one XHTTP link for each mode of each bridge with `xhttp`. The person selects an XHTTP link by hand.
  The default is off, and no other app changes. See "Client apps and profile formats" in the node-control README.

- exit-node, funnel-ingress, gateway-controller, node-control, tailnet-connector (#561): **The images use Alpine 3.25.** The base image of these components is Alpine 3.25 (was 3.24). node-control also uses `smithy-go` 1.32.0.

- terraform (#561): **The OCI module needs the OCI provider 10.** The Terraform module `exit-node-vm/oci` now needs `oracle/oci ~> 10.1` (was `~> 9.12`). A root stack that pins the
  old major version cannot init. The pins in `examples/private-repo/terraform/versions.tf` agree with the modules again.

## 0.23.0 - 2026-12-27

### Added

- node-control, tailguard, ansible (#393): **node-control manages the WireGuard peers of tailguard nodes.** node-control can manage the WireGuard peers of tailguard nodes (off by default: set `TAILGUARD_DB`). Each peer has an
  owner, an expiry, revoke, rotate and audit entries; client keys are derived from `ENROLL_SECRET_KEY` (no private key
  is stored), or the client brings its own public key. The new `tailguard-peer-agent` in the tailguard image pulls the
  peer set over the tailnet (node known by WhoIs and `TAILGUARD_TAG`, approval of its server key), applies it with
  `wg set`, and removes expired peers also when node-control is down. Turn it on with `COMPOSE_PROFILES=peer-agent` and
  `TG_PEERS_URL`, or `tailguard_peer_agent_enabled` in the role. See "WireGuard peers of tailguard nodes" in
  `apps/node-control/README.md` and "Peers from node-control" in `apps/tailguard/README.md`.

- reality-ingress, ingress-agent, node-control (#520): **XHTTP inbound on a bridge, for clients behind an HTTP edge.** `reality-ingress` can add an XHTTP inbound for clients that reach a bridge only through an HTTP edge. It is off by
  default (`xhttp_enabled`). The edge reaches the bridge on port 443, and Caddy passes the XHTTP path to xray. The
  agent adds every credential to the new inbound and publishes `xhttp` in `/v1/info`. See "XHTTP behind an HTTP edge"
  in the role README.

  `node-control` reads the `xhttp` key of a bridge and offers it in Clash profiles only, as a fallback after the direct
  bridge.

- (#520): **Example for the HTTP edge in front of an XHTTP bridge.** `examples/xhttp-edge/` describes the edge for XHTTP: what it must do, a Terraform that renders its settings and
  the bridge variables from one set of values, and the errors you can see.

- node-control (#528): **Warn about tailnet nodes ahead of the tailscale pin.** Attention and the Fleet page now warn about a node on a newer tailscale minor release than the pin, with the status
  `ahead`. For a server (tagged node), it is also a problem in `/fleet.json`, so `fleet-check.sh` fails. A person's
  device is only a note there. The pinned headscale is tested only with the pinned tailscale. Personal devices
  update themselves, so they can get ahead of it, as Tailscale 1.106 did with headscale v0.29.7 (#515). A later patch of
  the pinned minor release is still `newer`, with no warning.

### Changed

- exit-node, node-control, funnel-ingress, tailnet-connector, tailguard, ansible (#514): **Tailscale pin 1.106.4.** The tailscale pin `TAILSCALE_VERSION` is now `1.106.4` (was `1.104.7`). The exit-node, node-control, funnel-ingress,
  funnel-sidecar, tailnet-connector and tailguard images use this version. So do the `tailscale.com` Go module, the
  Ansible `tailscale` role default and the `tailnet-connector` chart `appVersion`. The e2e harnesses run
  `tailscale/tailscale:v1.106.4` clients.

### Fixed

- compose (#514): **The compose edge starts without PATHCHECK_BLOB_PATH.** The compose control edge failed to start without `PATHCHECK_BLOB_PATH`, with "File to import not found: pathcheck-".
  Compose passes `PATHCHECK` as an empty value, not an unset one, so Caddy did not use the default `off`. The Caddyfile
  now has an empty `pathcheck-` snippet too.

### Security

- reality-ingress (#532): **The bridge's nftables backstop drops connections from xray to the host's own addresses.** The `ingress_guard` backstop now drops every connection from the `xray` user to an address of the bridge itself
  (`fib daddr type local`). Before, a client could reach a service that listens on all addresses through the
  bridge's public IPv4 or IPv6 address. The loopback ports that xray needs stay open.

## 0.22.2 - 2026-12-24

### Security

- compose (#540): **The compose control edge uses Caddy 2.11.9.** The TLS edge of `examples/compose/control` is built from Caddy 2.11.9 (before: 2.10). The 2.10 line gets no more
  fixes. Caddy 2.11 fixes several security advisories, some of them high, among them path and host matcher bypasses.
  The `reality-ingress` role already used 2.11.9.

- funnel-ingress, gateway-controller, node-control (#546): **The images are built with Go 1.27.5 (GO-2026-7052).** The Go images are built with Go 1.27.5 and `golang.org/x/net` v0.65.0. This fixes GO-2026-7052 (CVE-2026-97047): a
  malicious backend behind the reverse proxy could cause high CPU use with a very large number of trailers.

## 0.22.1 - 2026-12-08

### Fixed

- headscale (#515): **headscale v0.29.8, so Tailscale 1.106 clients reach older peers.** The headscale image now uses headscale v0.29.8 (was v0.29.7). With v0.29.7, Tailscale 1.106 clients could not reach
  older peers. `tailscale ping` answered, but `tailscale ping --tsmp` and all traffic timed out. The server gave each
  peer the capability version of the wrong node, so the client started a handshake the peer does not answer
  (juanfont/headscale#3813). The e2e harnesses run v0.29.8 too.

## 0.22.0 - 2026-12-01

### Added

- tailguard (#391): **tailguard image with tailscale at the repo pin.** New image `ghcr.io/valentinalexeev/headlamp/tailguard`: the upstream tailguard image at a pinned digest, with
  tailscale at `TAILSCALE_VERSION` and the sidecar scripts `route-health.sh`, `track-exit-node.sh` and `verify.sh` in
  `/usr/local/bin`. `apps/tailguard/docker-compose.yml` runs all three services from it at a release version, not
  `ghcr.io/juhovh/tailguard:latest`, and no longer bind-mounts the scripts. The tailscale pin check covers the image.

- ansible, tailguard (#392): **Ansible role for tailguard.** New Ansible role `ansible/roles/tailguard`: installs Docker Compose and the pinned tailguard image, writes
  `docker-compose.yml`, `.env` and `wg0.conf`, makes the WireGuard server key on the host (Ansible never reads the
  private key, the run prints the public key), logs the node in with the one-time key `tailguard_authkey` through a
  0600 file that it removes, and checks the exit node and the egress. Peers are the variable `tailguard_peers`. The role
  is off by default: it runs only on hosts in the `tailguard` group (`examples/private-repo/ansible`). The manual
  procedure in `apps/tailguard/README.md` still works.

- node-control (#400): **node-control warns about expiring nodes and recovery keys.** The Overview shows attention items for nodes that expire in 14 days or less. It also shows items for untagged
  infrastructure nodes with an expiry date, and for recovery keys that expire in 14 days or less. The warnings are read
  only and on by default. `TAILNET_INFRA_NODES` names more infrastructure nodes. `TAILNET_RECOVERY_KEY_TAGS` sets the
  recovery key tags (default `tag:exit,tag:tailguard`, `off` turns them off). See "Expiry warnings" in the node-control
  manual.

- node-control (#401): **Expire a tailnet node from the node-control console.** node-control: the Nodes page has a section "Tailnet nodes" for nodes admins. **Expire node** asks for confirmation,
  shows what stops, expires the node in headscale and also expires the reusable pre-auth key it registered with, if that
  key is still valid. The node can then join again only with a new one-time key. The audit log records the admin, the
  node and the time (`node.expire`). New API: `GET /nodes/tailnet.json` and `POST /nodes/tailnet/{hsid}/expire` (nodes
  admin level; a tagged caller gets 403). See "Expire a node" in `apps/node-control/README.md`.

- compose (#423): **The compose edge can serve the test file of the path check.** The TLS edge of `examples/compose/control` can serve the test file of the bridge path check at
  `https://<HEADSCALE_DOMAIN>/<PATHCHECK_BLOB_PATH>/probe.bin`, from `${DATA_DIR}/pathcheck/probe.bin`. It is off by
  default: without `PATHCHECK_BLOB_PATH` in `.env` the edge has no such route. Set `ingress_pathcheck_blob_url` of the
  bridges to that URL. See "Path check test file" in the compose README.

- node-control (#424): **The Nodes page shows the path check of each bridge.** The detail of a bridge on the Nodes page has a **Path to the control host** section: the class of the last path check run with its meaning, since when and how many runs in a row, the count of each class over the 24-hour history of the agent, and the findings of the last run. `GET /enroll/ingresses` now also returns `pathcheck_text`, the text of each class. Class names are still checked, and the text comes from node-control, never from the bridge. See "Bridge path check" in the node-control manual.

- node-control (#429): **The policy console has a Map tab that shows the policy as an interactive graph.** node-control: the policy console has a new tab, `/policy/map` (`policy.view`, read-only, active with `POLICY_DB`). It
  draws the live policy as a graph with the vendored Cytoscape.js 3.35.0 core (MIT). You can pan, zoom and drag, switch
  between the `cose` and `breadthfirst` layouts, search names, ports and protocols, click a node to highlight its
  neighbours, see tooltips with the rule references and line numbers, and filter by kind. A table view shows the same
  paths as text. `make check-vendored` (part of `make lint`) pins the version and SHA-256 of the vendored file.

- node-control (#431): **A reachability diff of a draft policy in the policy console.** node-control: the policy console preview now shows a reachability summary under the text diff, for example
  "Reachability: 3 new paths, 1 removed path", and lists the added and removed edges and group members with their
  rule references. A path is an edge with each group replaced by its members, so a new group member counts too. The
  new API is `POST /policy/api/map/preview` (`policy.view`, same body as the preview, limit `POLICY_MAX_BYTES`): it
  returns the graph of the draft and its edge diff against the live policy. It changes nothing and never logs policy
  text. See the node-control README, section "Policy map".

- node-control (#432): **An Overview item for each policy selector that matches no node.** node-control: with the policy console on (`POLICY_DB`), the Overview shows one `info` attention item for each tag,
  group or user of the live policy that matches no headscale node. The item goes away when a node matches, links to the
  policy map with that selector selected, and can be acknowledged. A user that is only a tag owner or a group member
  gets no item. See "Selectors that match no node" in the node-control README.

- node-control (#437): **A device drawer on the Devices page for diagnosis.** node-control: click a device name on the Devices page to open its drawer. The drawer shows the first and last
  profile download and the format that the app asked for, the traffic and the credential state of each bridge
  ("Has the current credential", "Update pending" or "Not known yet"), the tailnet devices of a self-enrolled person
  (name, online, last seen) and a timeline (created, link issued, link used, profile downloaded, last traffic,
  extended, revoked). The new API is `GET /enroll/devices/{id}` (enrolment view level). node-control now stores
  `profile_format`, `created_at`, `invited_at`, `extended_at` and `revoked_at` for each device (SQLite and Redis,
  carried by export and import). Devices made before this version show no time for these events.

- node-control (#438): **The Devices page shows a health line for each bridge.** The enrolment Devices page has a **Bridges** strip above the table, with one line for each bridge: the sync state, whether the agent answered this page load and the time of its last answer, the egress self-test and the path check class. A line is red when the sync is pending, the agent did not answer or the egress self-test fails, and amber when the path check class is not `ok`. `GET /enroll/devices` returns the same data in `bridges`. The Traffic column header now reads "Traffic (partial)" instead of "Traffic*" when a bridge did not answer. No connection log and no client addresses are shown. See "Bridges" in the node-control manual.

- node-control (#441): **Fix-it actions on a device row of the Devices page.** A device row on the Devices page has new actions. "Rotate credential" (a set-up device) gives the device a new subscription URL; the old one stops working. "Push now" (while a bridge has an update pending, also in the sync note) sends the credentials to every bridge at once through the new route `POST /enroll/sync` (operate level of enrolment, audit action `bridge.push`). "Copy support info" copies a summary of the device (state, bridges, last traffic) with no link, URL, UUID or secret. "New link" stays on a device that is not set up.

- node-control (#447): **Trusted email domains for the admin sign-in.** `ADMIN_OIDC_TRUSTED_EMAIL_DOMAINS` (off by default) lets the admin sign-in accept an email in a listed domain when the
  identity provider sends `email_verified` false or no claim. The email must still be the tailnet login. See "Trusted
  email domains" in the node-control README, also for the Authentik, Keycloak and Entra ID mappings.

- node-control (#450): **The self-enrolment page shows when each own device was last active.** `/me` has a "Last active" column for each own device. It shows the later of the last traffic and the last profile download, as a relative time with the exact UTC time on hover. "Never" means neither happened. The value can be up to about 5 minutes old. See "Last active" in the node-control manual.

- node-control (#461): **Tailnet grants to group:<name> resolve from the OIDC groups of the owner.** A tailnet grant to `group:<name>` on a bridge in `"tailnet_access": "grants"` mode can now give access. Set
  `OIDC_GROUP_GRANT_HOURS` (1 to 720, more than `OIDC_RECHECK_MINUTES`): node-control then stores the groups claim of
  each OIDC sign-in on `/me` (only the `OIDC_ALLOWED_GROUPS` values when that is set), refreshes it at each re-check,
  and matches group grants against it. The groups stop counting after N hours without a sign-in or re-check, after a
  sign-out on `/me`, and when the person is locked. The bridge page shows each group grant with its number of matching
  devices. The default is 0: off, and group grants stay "not resolved", as before. See "Group grants" in the
  node-control README.

- node-control (#469): **node-control asks for a new sign-in before sensitive console operations.** node-control: with `ADMIN_OIDC_REAUTH=1` (off by default, needs `ADMIN_OIDC_REQUIRED=1`), a sensitive route of the
  console on HTTPS (key, grant, role, secret and policy changes) needs a sign-in of the last `ADMIN_OIDC_REAUTH_MINUTES`
  (default 3). An older session gets a new sign-in with `prompt=login` and `max_age`. An identity provider that does not
  prove the new sign-in with `auth_time` is refused and the session ends (`ADMIN_OIDC_REAUTH_UNPROVEN=logout`, the
  default), or accepted with a warning in the log (`warn`). `ADMIN_OIDC_REAUTH_ROUTES` adds or removes routes. See
  "Re-authentication for sensitive operations" in `apps/node-control/README.md`.

### Changed

- exit-node, node-control, funnel-ingress, tailnet-connector, ansible (#434): **Tailscale pin 1.104.7.** The tailscale pin `TAILSCALE_VERSION` is now `1.104.7` (was `1.104.5`). The exit-node, node-control, funnel-ingress,
  funnel-sidecar and tailnet-connector images, the `tailscale.com` Go module, the Ansible `tailscale` role default and
  the `tailnet-connector` chart `appVersion` use this version.

- node-control (#439): **Devices filters for troubleshooting.** The Devices page has a new filter **Needs help** (set up but no traffic yet, or no traffic for more than 7 days), and
  it is the default. The filters **Active**, **Expiring soon**, **Not set up**, **Revoked** and **All** stay. A link
  without a filter now opens **Needs help**, not **Active**: use `?filter=active` for the old view. The search also finds the email of a person. The row of
  a person or an owner shows counts, for example "2 devices · 1 connected today · 1 not set up". See "The Devices page
  tree" in the node-control README.

- node-control (#440): **Less noise in the Devices table.** The Devices page shows one row for each person. A device that an operator enrolled for the email of a person is in the
  row of that person, marked "enrolled by an admin" (Lock does not revoke it). A waiting invitation for the email of
  such an owner is in the row of that owner, not under "Invited, not signed in yet". The table has no Owner column: the
  row of the person or the owner gives it. The Expires column shows days ("in 84 days"), with the date on hover. Two
  devices with the same name in one row get a mark. See "The Devices page tree" in the node-control README.

- **BREAKING** node-control (#448): **The console on HTTPS needs the OIDC sign-in as a second factor.** With `ADMIN_OIDC=1`, the console on HTTPS now needs the OIDC sign-in on each request, in addition to the tailnet login
  (`ADMIN_OIDC_REQUIRED`, default `1`). Without a session, a page load goes to the sign-in and comes back to the page.
  An API call gets `401`.

  A session ends after `ADMIN_OIDC_IDLE_MINUTES` without a request (default 30). The top bar
  shows "Sign in" or "Signed in as" and "Sign out". The plain listener on port 80 does not change: it is the break-glass
  way in, with one factor. See "Required sign-in" in `apps/node-control/README.md`.

- **BREAKING** terraform (#467): **The GCP modules need the Google provider 8.** The Terraform modules `exit-node-vm/gcp` (#462) and `control-host/gcp` now need the Google provider `~> 8.11`
  instead of `~> 7.0`. The plan tests of both modules pass with provider 8.12.0. The resources and the inputs of the
  modules do not change.

### Security

- **BREAKING** tailguard (#390): **tailguard joins as a tagged node with internet-only access.** tailguard joins the tailnet with a one-time pre-auth key for `tag:tailguard` (new in `tagOwners` of the example
  policies), not as a user. The example policy gives the tag only `autogroup:internet`, so a WireGuard peer reaches no
  tailnet address. The exit-node tracker selects only exit nodes with `EXIT_NODE_TAG` (default `tag:exit`). Three
  settings are now required in `.env` and `docker compose up` stops without them: `TG_LAN_ACCESS` (`0` internet only,
  `1` the LAN of the host too), `TG_STATUS_PORT` (empty = status page off; it replaces `TG_WEBUI_PORT`) and
  `TG_BIND_ADDR` (the host address of the published ports; `0.0.0.0` = all). See `apps/tailguard/README.md`.

## 0.21.2 - 2026-11-23

### Added

- node-control, docs (#449): **A checklist for the admin console on HTTPS.** The node-control README has "Admin console on HTTPS: checklist": the policy rule for `tag:node-control:443` and
  `tag:node-control:53`, split DNS, the IdP client, the first sign-in and a troubleshooting table. `docs/dns.md` tells
  that the people who use the serve names need port 53 of node-control. The example policy of `examples/compose/control`
  has the console rule for `admin@` and its policy tests.

### Changed

- ci, scripts (#455): **Changelog fragments in changelog.d.** A pull request now adds one file `changelog.d/<issue>-<slug>.md` instead of a line in `CHANGELOG.md` and a section in
  `UPGRADING.md` (format: `changelog.d/README.md`, after agentdev#448). `scripts/changelog.sh release` makes both release
  sections from the fragments; `forward` brings a patch release of `maint/X.Y` back to `main`. The workflow `changelog`
  fails a pull request that changes code without a fragment (label `no-changelog` to skip) or edits these files directly.
  `check-release.sh` refuses a tag while a `status: done` fragment is left.

- node-control, funnel-ingress (#463): **Go module updates.** The Go modules of node-control and funnel-ingress use newer minor and patch versions of the AWS SDK for Go v2
  (`config`, `credentials`, `autoscaling`, `ec2`, `route53`) and `golang.org/x/oauth2` 0.38.0. No setting changes.

### Fixed

- node-control (#445): **The HTTPS console accepts its own name.** The admin console on HTTPS answered `400 Invalid host header` to its own name unless `ADMIN_CONSOLE_NAME` was also
  in `ENROLL_ALLOWED_HOSTS`. The TLS listener now accepts only `ADMIN_CONSOLE_NAME`, with no extra setting.
  `ENROLL_ALLOWED_HOSTS` guards the plain admin listener on port 80, as before. At startup, a `listener hosts` log
  line shows the names that each admin listener accepts.

- node-control (#446): **A refused admin sign-in names the failed check.** A refused admin sign-in names the failed check: no email in the ID token, an email that is not verified
  (`email_verified` false or missing), or another account. The page and the log line `admin sign-in refused` (field
  `reason`) give the cause. Only the log shows the email of another account. Before, every refusal said "not your
  tailnet login". The node-control README has a "Sign-in refused" table.

## 0.21.1 - 2026-11-17

### Fixed

- node-control Devices page (#436): a device made on the self-service page no longer shows "Link not used yet" forever. node-control records the first and the last download of a device's profile (`profile_at`, `profile_last`; times only), and the state is now **Not set up**, **Set up, no traffic yet** or **Active**. A self-enrolled device gets no "New link". The Client column is gone (for a self-enrolled device it was always `sing-box`). The row of a person or an owner says "last connected" (the newest traffic of its devices) instead of the last sign-in to the web page, which moved to the hover text. The Traffic column is now marked partial whenever a bridge does not answer the stats request; before, only a bridge with a pending update marked it, so "-" could mean a bridge that was down.

### Added

- ADR 0006 (#395): no route that a tagged node can reach mints, returns or forwards a pre-auth key, an API key or an admin credential. Keys reach a node only through the operator. A new test (`TestNoKeyRouteForTaggedNodes`) runs every node-control module behind the production Authorizer and calls every admin route as each machine tag: only the node's own machine routes answer, no answer has a key, and no key is minted. A new machine route fails the test until it is checked against the ADR.

## 0.21.0 - 2026-11-16

### Added

- node-control: `GET /policy/api/map` returns the live headscale policy as a graph of selectors and "who can reach what" edges, with the rule and line of each edge (#428, ADR 0005). It is read-only, needs `policy.view` and is available when the policy console is on (`POLICY_DB`). The idea comes from tailscale-network-topology-mapper by SimplyMinimal. The map page follows in #429.
- task-runner role: `task_runner_profile: small` for a shared 1 vCPU / 1 GB host (#215). It lowers the limits, uses Playwright's Chromium instead of Google Chrome in sessions, adds memory-saving session browser flags, a 1 GB swap file and the removal of snapd and multipath-tools. New variables `task_runner_session_chrome`, `task_runner_session_browser_flags`, `task_runner_swap_mb` and `task_runner_trim_services`. The image builds on a slim Node base (for example `node:22-trixie-slim`): the run stage then installs only the headless shell of Chromium, and the run image is 891 MB instead of about 2.5 GB. Tested on a 1 GB Debian 13 VM: a task run and a session with two tabs, with no OOM kill (numbers in the role README, "Smaller nodes").
- node-control: a secret variable can be a Google Secret Manager reference, `gcpsm://projects/<project>/secrets/<secret>[/versions/<n>]` (#361). node-control reads it once at start with Application Default Credentials and does not start when a read fails. It applies to the secret variables of the fingerprint list and `REDIS_URL`, not to `AWS_SECRET_ACCESS_KEY` (refused). Without a reference, nothing changes and no call is made.
- node-control: `REDIS_CA_FILE`, a PEM file of CA certificates for a `rediss://` `REDIS_URL` (#361), for example the server CA of Memorystore with in-transit encryption. Unset: the system roots, as before.
- task-runner: roles and a slot for each role (#324). The image has two stages, `run` (Playwright and its Chromium) and `session` (plus Xvnc, openbox, noVNC and Chrome). The Ansible role builds `run` only unless `task_runner_roles` has `session`, so a task-only node gets no session tools. New `task_runner_shared_slot` (default `true`, no change): with `false`, a run and a session each have their own slot and their own memory limit (`task_runner_session_memory`), so a session no longer makes the node busy for scheduled tasks. Preflight checks that both containers fit in `task_runner_memory_max`. `GET /v1/health` adds `roles`, `run_busy`, `session_busy` and `shared_slot` (additive, `runner-api` stays 1). The Fleet page shows the roles of each runner. New runner settings `RUNNER_SESSION_IMAGE`, `RUNNER_SESSION_MEMORY` and `RUNNER_SHARED_SLOT`.
- Terraform module `control-host/gcp` (#359), the GCE twin of `control-host/aws`: one VM with Docker (Ubuntu 26.04 LTS Minimal, Shielded VM, OS Login), a separate data disk at `/srv/headlamp/data` with `prevent_destroy` and daily snapshots, a static address on the VM or on an external passthrough network load balancer (`load_balancer`), a firewall for 443/tcp, 80/tcp and 3478/udp (SSH only from `admin_cidrs`), and a service account with no project role. As options, it can change one Cloud DNS zone (`dns_zone`) and read listed secrets (`secrets`). `make test-control-host-gcp` runs its plan checks. The compose README has a "GCP" section.
- node-control: sign in with OIDC on the admin console (#366), off unless `ADMIN_OIDC=1`. A stored `group:<name>` grant (#123) then applies to a signed-in admin. The console stays tailnet-only: every route still asks WhoIs, and the sign-in only adds the ID token's groups to the caller's tailnet login, when the verified email is that login. The session (default 8 hours, `ADMIN_OIDC_SESSION_HOURS`) is bound to the login. For the HTTPS redirect and the Secure cookie, node-control also serves the console at `https://<ADMIN_CONSOLE_NAME>` (default `console.<SERVE_ZONE>`) on its tailnet address, port 443, with the serve certificate, so serve must be on. The name resolves through the serve DNS answers. Routes: `/auth/login`, `/auth/callback`, `/auth/me`, `POST /auth/logout`.
- The compose edge can keep the funnel record `*.<FUNNEL_DOMAIN>` on its public address with the Caddy
  `dynamic_dns` plugin: `FUNNEL_DDNS` is `route53`, `cloudflare`, `googleclouddns` or `rfc2136` (#384). It uses the
  DNS-01 credentials of the edge. A Go e2e test runs the `rfc2136` snippet against BIND (`tests/e2e`).
- node-control `FUNNEL_DNS_CHECK=lookup`: it looks the funnel record up and shows its status, with no DNS credentials.

- ingress-agent: a path check from the network of a bridge to the control host, off unless
  `INGRESS_PATHCHECK_TARGET` is set (role: `ingress_pathcheck_target`). Every 15 minutes (with jitter) it probes DNS,
  TCP, TLS with and without the server name, the headscale health path, the DERP upgrade and STUN. It reads the
  bridge's own `tailscale status`. Optionally it times a transfer against a reference host within a daily byte budget.
  It classifies the run (`ok`, `ip-blocked`, `sni-blocked`, `derp-blocked`, `throttled`, `stalled`, `udp-blocked`,
  ...) and serves it with a 24-hour history at `GET /v1/pathcheck`. node-control shows a "Bridge paths" line on the
  overview and an Attention item for a bridge with the same bad class in two runs in a row. It collects the data for
  the decision about wrapping the edge-to-central traffic; it changes no traffic and opens no port.

### Changed

- exit-node (#394): `TAILSCALE_AUTH_KEY` is for the first login only. With a valid node state the node logs in without it, so a one-time key works and a reusable key is no longer needed. The key goes to tailscale through a 0600 file that is removed after the login; it is not on a command line or in the environment of `tailscaled`. A used or expired key with no state no longer loops on the login: the node logs one clear error, waits, and the health check answers 503. A Go e2e test runs the image against a real headscale (`make test-exit-node-key-e2e`).
- Shell scripts: `set -eu` (bash: `set -euo pipefail`) in every production and helper script (#368). This covers the exit node (`start.sh`, `health.sh`), the tailguard watchdogs, the session entrypoint of the task runner, `fleet-run.sh`, `release-preflight.sh`, `smoke-test.sh` and the node-control helpers. Each command that may fail in normal work is guarded, so the behaviour stays the same: a failed probe is still a failed check, and a watchdog loop never stops on one error. `start.sh` now stops at once with a clear message when `HEADSCALE_LOGIN_SERVER` or `TAILSCALE_AUTH_KEY` is not set. `make lint` runs the new check `scripts/check-set-eu.sh` (ADR 0002 rule 8). Its allow list holds the 45 test harnesses that #382 moves to bats-core and Go.

### Deprecated

- task-runner role: `task_runner_session_enabled` (#324). Use `task_runner_roles: [run, session]`. It still works and is removed before 1.0.0.
- node-control `FUNNEL_DNS_PROVIDER` (and `FUNNEL_DNS_ZONE`, `FUNNEL_DNS_CLOUDFLARE_TOKEN`). Use `FUNNEL_DDNS` at the
  edge and `FUNNEL_DNS_CHECK=lookup`. node-control logs a warning at start.

## 0.20.1 - 2026-11-15

### Fixed

- node-control tests: `TestTasksActivity` no longer fails when a run ends at second 12.5 of a minute (#364, #375).
- Scripts: `set -e` in `enroll-backup.sh`, `measure-memory.sh`, `check-denylist.sh` and `fleet-check.sh`, so a failed step stops the script (#368, #379).

## 0.20.0 - 2026-11-15

### Added

- exit-node-vm/gcp and node-control `gcp` provider (#214, with #221, #223, #226): a GCE exit node that keeps its headscale identity across stop and start. One VM, no instance group, so a stop keeps the boot disk and the tailscaled state; a Spot VM is stopped, not deleted, on preemption. The auth key comes from Secret Manager (a plan-time switch, read by a service account that may read that one secret only); labels go on the instance and its boot disk. `tag:cloud-gcp` nodes: node-control finds the VM by name in one aggregated call (`GCP_ZONES` narrows it), takes the project from `GCP_PROJECT` or the metadata server on GCE, and refuses a VM without the label `headlamp-exit-node=true`. Credentials are Application Default Credentials. `make test-exit-node-gcp` runs the module's checks.
- node-control tasks: failure classes (#323). Each failed or lost attempt has a class, `transient`, `structural` or `unknown`, on the run (`GET /runs/{id}` field `class`), on the Tasks page and as the new `class` label of `task_runs_total`. A `no eligible node` failure stores the nodes left after each filter (`counts` and `detail`: tagged, matching, online, with address, healthy), shown on the Tasks page and in the Attention item, for example `no eligible node (tagged 0)`. New `on_failure.streak` (default `1`, no change) holds the failure message until that many failed sequences in a row. New optional `on_recovery` block sends one message on the first success after a failure message. Failure messages get the variables `{class}` and `{detail}`. The README has the class table and the alert `increase(task_runs_total{class="structural"}[1h]) > 0`.
- node-control: a **Bridge selection** console page (#314), off by default (`ENROLL_SELECTION_UI=1` turns it on). An admin (`enroll.admin`) can change the `urltest` values (tolerance, interval, URL, strategy), the group and order of each bridge, and drain a bridge from new profiles, without an edit of `enroll.json` or a redeploy. It cannot change the host, keys, short ID, SNI, port or tokens. Precedence: console, then `enroll.json`, then the built-in default; the page shows the source of each value. A change is validated (and checked with `sing-box check` when the binary is on the `PATH`) and previewed before it applies; a one-step revert is available. The audit log records each preview, apply and revert with the old and new values. The values are in the new table `selection_doc` (SQLite) or `<prefix>:selection` (Redis). With no console value, each profile is byte for byte the same as before. `scripts/bridge-selection.sh diff|pull` writes the console values back to `enroll.json`, like the ACL pull command (`make test-bridge-selection`).
- `docs/gcp.md`: how to run the central nodes of headlamp on Google Cloud, with the status of each part (works, works with settings, gap) and the gaps as follow-up work (#40).

### Changed

- node-control tasks: a structural failure (`no eligible node`, `ambiguous target`, `script not found`, `secret not configured`) now ends the sequence at once (#323). The module skips the retries left and sends the failure message after the first attempt, with the `on_failure` cooldown still applied. Before, it retried and sent the message only after the last attempt.

## 0.19.0 - 2026-11-14

### Added

- gateway-controller: a new chart `charts/gateway-controller` and image `gateway-controller` publish in-cluster Services on the tailnet from Gateway API resources (#338), off until installed. It owns the GatewayClasses `headlamp-serve` (tailnet-only names) and `headlamp-funnel` (public names through funnel-ingress). For each `Gateway` it runs one `funnel-sidecar` Deployment with the key Secret of `spec.infrastructure.parametersRef`, and builds `FUNNEL_SERVICES` from the listener hostnames and the ClusterIP of each `HTTPRoute` or `TCPRoute` (TCPRoute only when its CRD is installed) `backendRef`. It writes `Accepted` and `Programmed` and the tailnet address into the status of the `Gateway` and its routes, needs a `ReferenceGrant` for a Service in another namespace, and sets `Accepted=False` on a route with a path or header match or a filter. The controller cannot read Secrets. See ADR 0003. `make test-gateway-controller` and `make test-gateway-controller-e2e` test it.
- funnel-sidecar: the `/readyz` body has `addresses`, the tailnet addresses of the node (#338).
- node-control: the tailnet DNS module has zones, more record types, rules per user or tag, and a console page (#285). A record has a `type`: `A` (the default; `AAAA` is the same type; `addresses`, `node` or `tag` as before), `CNAME`, `TXT` or `SRV`. A CNAME is followed inside the tables. A record can have `rules`: the first rule whose `users` (tailnet logins) or `tags` match the client (WhoIs on the query source) gives the answer; other clients get the data of the record. Zones (`POST /dns/zones`, `DELETE /dns/zones/{name}`) are kept in SQLite or Redis (`<prefix>:zones`): a name in a zone without a record is `NXDOMAIN`, and one split line covers the zone. The headscale extra-records file keeps only `A` records without rules; the others need a split line, and `GET /dns/state` lists it (`in_file`, `zone`, and a `split` line per zone and per record that the file does not hold). The console has a **DNS** page (`dns.view`, changes with `dns.admin`). The serve zone does not change. Records of 0.18 read as `A` records with no change. `make test-tailnet-dns-e2e` checks two clients with different tags against a real headscale.
- node-control: serve certificates from a public ACME CA (#334), off by default. With `SERVE_CERT_SOURCE=acme` (default `ca`, no change), node-control gets one wildcard certificate (`*.<SERVE_ZONE>`, plus the parent wildcard of each deeper service) with DNS-01 through `SERVE_ACME_DNS` (`googlecloud`, `route53`, `cloudflare` or `rfc2136`; credentials from the lego environment variables or workload identity). `SERVE_ACME_EMAIL` is required; `SERVE_ACME_DIRECTORY` defaults to Let's Encrypt production (use staging first). The account and certificate keys are sealed with `NODE_CONTROL_STATE_KEY`; the certificate renews at two thirds of its life, and a failed order keeps the old one. Proxies get it through `POST /serve/v1/cert`. Devices need no serve CA (`/serve/ca.crt` is 404 in this mode). The serve zone must be a public DNS zone you control. `make test-serve-acme-e2e` checks it with Pebble and an RFC 2136 DNS server.
- funnel-sidecar: serve mode accepts a shared certificate with its key from node-control (serve-api 2), and can read the pair from `FUNNEL_SERVE_CERT_FILE` and `FUNNEL_SERVE_KEY_FILE` (reloaded on change) instead of node-control.
- tailnet-connector chart: `serve.certificate.source: node-control|cert-manager` (default `node-control`, no change). With `cert-manager`, the chart makes a cert-manager `Certificate` for each serve proxy with `serve.certificate.issuerRef`, and the proxy reads its Secret.
- Compatibility matrix: new interface `serve-api` (node-control and funnel-sidecar), now 2. node-control still accepts 1 with `SERVE_CERT_SOURCE=ca`; with `acme` it answers `426` to a sidecar older than 0.19.0.
- Ansible role `ssh-ca` (#345): sshd accepts user certificates of the listed CAs, maps certificate principals to accounts, and (optional) presents host certificates signed on the controller (with a key file or through ssh-agent). The drop-in is checked with `sshd -t` before it is installed; `authorized_keys` keeps working as the break-glass path. `scripts/ssh-cert-sign.sh` makes a throwaway key and a short-lived certificate (at most 24 hours, no forwarding, optional `source-address`) for one CI job, with the CA key held only in a private ssh-agent. Off until a site applies the role. `make test-ssh-ca` and `make test-ssh-ca-e2e` test them.
- funnel-ingress: the setting `FUNNEL_HSTS` (off by default) sends `Strict-Transport-Security` on responses for service hosts that the client reached over HTTPS, and replaces a backend's own header. It accepts `max-age=<seconds>` (at most two years) with an optional `; includeSubDomains`, not `preload`. Without the setting, nothing changes. A Kubernetes service published through the funnel, with no TLS proxy of its own, needs it to pass an HSTS check.

### Changed

- Go minor and patch updates of node-control (#337); `azure/setup-helm` 5.1.0 in CI (#336). node-control also takes grpc 1.83.2, go-jose 4.1.6 and otel 1.47.0 for open security advisories (#344).
- CI and images run on maintenance branches `maint/X.Y` too, and a patch release can be tagged there (#348, #350). See "Maintenance branches" in VERSIONING.md.

## 0.18.1 - 2026-11-14

### Changed

- node-control: with `COMPAT_STRICT=true`, a component that reports no interface version (older than 0.18.0) is refused too, not only an incompatible one (#322). An ingress agent gets no credentials, the funnel ingress gets `409`, a task runner gets no task. It shows as "At risk" in Attention, as a problem in `/fleet.json` (`fleet-check.sh` exits 1) and as "refused" on the Fleet page. A component that has not answered yet is not refused. Without `COMPAT_STRICT`, nothing changes.
- Images: Alpine 3.24 base images for exit-node, funnel-ingress (and its sidecar), node-control and tailnet-connector; Go minor and patch updates of node-control (#335). Dependabot now opens one PR per kind of update (base images, compose images, Terraform providers).
- Docs: a Gateway API implementation behind one serve proxy (`tailnet-connector` chart README) or behind `funnel-sidecar` (funnel-ingress README) (#338).

## 0.18.0 - 2026-11-12

### Fixed

- node-control console: the **Invite** button of the "Invite a person" form is aligned with its inputs (#315).
- node-control: a provider secret that Docker Compose shortened (a `$` in an `env_file` value) was hard to find (#302). At start, node-control now logs a `credential fingerprint` line for each set secret: its name, length and the first 8 hex digits of its SHA-256, never the value. An OpenStack 401 now says to check the value in the container. The compose example says to write secret values in single quotes. `make test-compose-env` checks the rule on docker.

### Added

- node-control: tune and group the bridge selection of device profiles (#313), off by default. The optional `urltest` object of `enroll.json` sets `tolerance`, `interval` and `url` of the test groups, and, for Clash and mihomo only, a `load-balance` `strategy` (`round-robin` or `consistent-hashing`). The optional `group` of a bridge makes one test group per group of bridges in each mode, under one top-level group. Without these options, profiles are byte-identical to before. `make test-profile-clients` checks the profile goldens with the real sing-box and mihomo.
- node-control: self-service **Extend** on `/me` (#301), off by default. With `OIDC_EXTEND_WINDOW_DAYS` (and optional `OIDC_EXTEND_GRACE_DAYS`), a person extends an own device in the last days before its expiry, or shortly after it. The device keeps its id, UUIDs and subscription URL, and the new expiry is now plus `OIDC_DEVICE_DAYS`. node-control re-checks the person at the identity provider first: a person out of the allowed groups gets 403 and is locked. Outside the window, 409. The edge path lists allow `/me/devices/<id>/extend`.
- A compatibility matrix between components (#300). Each interface between node-control and another component has an interface version: `agent-api`, `funnel-api` and `runner-api`, now 1. The ingress agent reports it in `/v1/info` (`api`), the funnel ingress in its state report, the task runner in `/v1/health`. node-control compares it with its embedded matrix (`apps/node-control/internal/compat/compat.json`). An incompatible part is a problem on the Fleet page and an Attention item, and `fleet-check.sh` exits 1. A part that reports no version is a note.
- `COMPAT_STRICT=true` (default `false`) also makes node-control refuse an incompatible part. The ingress agent gets no credentials, the funnel ingress gets `409`, and the task runner gets no task.
- CI: `scripts/check-compat.sh` fails a PR that changes an interface without a change of the matrix (or a `compat: unchanged <interface>` line).
- node-control: tailnet DNS module (#286), on with `TAILNET_DNS_DB` (SQLite) or `TAILNET_DNS_REDIS=1` (the shared Redis of `REDIS_URL`, key prefix `TAILNET_DNS_REDIS_KEY`, default `<app>:dns`; `REDIS_URL` alone does not turn it on). node-control answers the tailnet names on its tailnet address (the listener it shares with serve): records managed through a new API (`GET /dns/state`, `POST /dns/records`, `PUT`/`DELETE /dns/records/{name}`, permission `dns.view`/`dns.admin`), the headscale `dns.extra_records` from its netmap, the serve zone and the MagicDNS names of the nodes. Answers hold only tailnet addresses; other names are refused. A record points at fixed tailnet addresses, one node, or the online nodes with a tag, and follows them. `GET /dns/state` gives the `dns.nameservers.split` lines, so tailnet devices get the managed names too (a managed record can replace an `extra_records` entry without a headscale restart).
- node-control: the tailnet DNS module can give its records to every tailnet device (#286). With `TAILNET_DNS_EXTRA_RECORDS_FILE`, it writes them (one A or AAAA entry per name and address, `node` and `tag` targets resolved, offline nodes left out) into the file of headscale's `dns.extra_records_path`, which headscale applies without a restart. Devices then resolve the names themselves, also while node-control is down. The file is written only on a change, atomically by rename, and never emptied by a failed refresh; `GET /dns/state` shows it and gives no split lines while it is on. It needs a directory shared with headscale (the compose example mounts `${DATA_DIR}/dns` into both; `extra_records_path` stays commented out, because headscale does not start while the file is missing). `make test-tailnet-dns-e2e` checks it against a real headscale. A tailnet device gets one address per name (tailscale answers the first); bridges get all of them from node-control.
- `docs/dns.md`: one manual for all DNS in headlamp: headscale settings, tailnet devices and split horizon, the xray resolver of bridges, exit node routes, the node-control DNS server (serve and tailnet DNS), funnel records, the Kubernetes connector, tailguard and the control host, with a table of which client gets which answer.
- Bridges reach tailnet services by name (#286). node-control sends the resolver (`tailnet_dns`: its address and the list of tailnet names) to each bridge with `tailnet_access` `all` or `grants`. ingress-agent puts node-control first in the xray `dns` section for exactly these names (`skipFallback`, `finalQuery`, `expectedIPs` of the tailnet ranges), through `via-exit`. The names resolve to tailnet addresses, so the tailnet rule of a granted client matches; a name with split DNS no longer resolves to its public address. The site must let the bridge tag reach node-control on TCP port 53 in the headscale policy. Off until `TAILNET_DNS_DB` or `TAILNET_DNS_REDIS=1` is set; an older agent ignores the new key.

### Changed

- The `ingress-agent` role builds the agent with the repo version of the last commit that changed the agent, not of the release. A release that did not change the agent no longer restarts it.
- node-control: the self-service pages (`/me`, `/pick`, `/app`) and the enrolment landing page use the console fonts and colours, light and dark (#306). The public listener serves one stylesheet at `/s/style.css` and its fonts at `/s/fonts/`. The pages have no inline style. The edge path lists (`enroll-paths.caddy`) now allow `/s/`.
- ingress-agent: on a bridge that gets a tailnet resolver, a client without a tailnet grant also resolves the listed names to tailnet addresses, and the block rule stops it (before, it reached the public address of a split-DNS name through the exit node). xray has one resolver for all clients.

## 0.17.0 - 2026-11-11

### Added

- node-control: Throne in the client catalog (#295). `client: "throne"` makes a device with the `uri` format. The app picker shows a Throne button on Android, Windows, macOS and Linux (Throne has no iOS app), with the import link `throne://addsub/<standard Base64 of URL#name>`. On Android the button checks for the app (`com.nb4a.throne`); Throne is not on Google Play, so a site gives its download link in `clients[].install.android`.

### Changed

- node-control: the Devices page is one tree of people, owners, devices and invitations (#287). Each self-enrolled person is one row, with their state, last sign-in, **Lock** / **Unlock** and **Invite device**; their devices and invitations are under it. Each owner that an operator typed is one row with its devices. A waiting invitation for an email that has not signed in yet is under "Invited, not signed in yet", and moves under the person after use. A closed row shows its counts (devices, how many need attention, invitations waiting). The filters still apply; a new search box finds people, owners, devices and invitation emails and opens what it finds. Open rows stay open across the refresh and in the URL (`?open=`). The separate People and Invitations tables are gone; the invitation form stays. No change to the APIs or permissions.

## 0.16.1 - 2026-11-11

### Fixed

- node-control Activity: self-enrolled people show by their email, not by `oidc:<subject>` (#290). This is for the actor of self-enrolment, self-revoke and invitation use, and in the detail of a lock, an unlock and an owner tailnet grant. The audit log keeps the identifier, because an email can change. Locks, unlocks and invitations (made, withdrawn, used) now show in Activity at all; before, the log had them, but the page left them out.
- node-control self-enrolment: a person whose recorded headscale user was deleted (for example a duplicate removed by hand, the #253 workaround) could not add a device again; every try showed "Something went wrong" (#288). node-control now checks that the recorded user is still in headscale. If it is not, it clears the record and finds or makes the right user. A failed step now writes the step and a safe cause to the log (`step=headscale_user cause=user_not_found`), never text from headscale.

### Security

- Go 1.27.4 for node-control and funnel-ingress (GO-2026-6859 in `net/http`, fixed in 1.27.4). The images, the CI test job and `make vulncheck` use it.

## 0.16.0 - 2026-11-10

### Added

- node-control self-enrolment: an app page for iPhone, `/me/devices/{id}/app/{app}` (#271). It has Safari's Smart App Banner, which shows **Open** when the app is installed and **Get** when it is not, and gives the import link to the app. On an iPhone, the app picker buttons open this page, and **Open without the check** under each button is the import link itself (it also works while the edge does not proxy the new path). The client catalog has the App Store id of each app (sing-box: "sing-box MT", the listing that the sing-box documentation links). `enroll.json` `clients[].app_store_id` replaces it. Without an `ios` store link, each picker view that lists iOS links (iPhone, and **Show all apps**) shows the App Store page of the id. `enroll-paths.caddy` has the new path.
- node-control self-enrolment: an app check on Android (#271). Each Android picker button is an `intent://` link with the app's package: Chrome opens that app when it is installed, else the fallback (the site's `android` store link, else the Google Play page for an app on Google Play, else the picker with a "not installed" note). **Open without the check** keeps the plain import link. The catalog has the Android package of sing-box (`io.nekohasekai.sfa`), Karing (`com.nebula.karing`) and Clash Mi (`com.nebula.clashmi`); `enroll.json` `clients[].android_package` replaces it. The picker now shows a default Google Play link for sing-box in each view that lists Android links (as it shows the App Store link for iOS), unless the site gives an `android` link or its own package.
- node-control: Happ in the client catalog (#278). `client: "happ"` makes a device with the `uri` format. The app picker shows a Happ button on iPhone, Android, Mac, Windows and Linux, with the import link `happ://add/<subscription URL>`. The Hysteria 2 e2e test now also checks the `uri` links in an xray-core client, on VLESS Reality and on Hysteria 2 with Salamander.
- `examples/compose/control/backup/`: sample continuous backup, restore and recovery drill for the control host (#262). Litestream replicates the headscale database and the node-control SQLite files (`policy.db`, `enroll.db`) to S3-compatible storage about every 10 seconds; `backup.sh` copies each night what Litestream does not cover (headscale noise and DERP keys, the node-control enrolment export with `ENROLL_REDIS=1`, a Redis snapshot); `restore.sh` puts it all back on a new host and never writes over a live database; `drill.sh` restores into a temporary directory on the live host and compares counts and key hashes. Compose overlay, systemd timer sample and an STE manual included.
- Health checks and self-tests (#196):
  - ingress-agent: `GET /v1/egress`, a bridge path self-test. Every minute the agent requests a URL through the SOCKS port of the exit node (`INGRESS_EGRESS_SOCKS`, `INGRESS_EGRESS_URL`; role variables `ingress_egress_socks`, default the `socks_listen` of `reality-ingress`, and `ingress_egress_url`). node-control shows a failed self-test as a critical Attention item, and `GET /enroll/ingresses` has the results in `egress`. It finds the case where every component is healthy and clients get no reply (an offline or replaced exit node, or no `autogroup:internet`, #259).
  - exit-node: a health endpoint on port 9002 (`HEALTH_PORT`): tailscaled Running, the approved exit route, forwarding, NAT and the internet. `fly.toml` checks it. On a kernel without `xt_connmark` (Fly), `start.sh` logs one `info:` line that explains the "router config failed (enabling connmark rules ...)" line of tailscale.
  - node-control: `HEALTH_LISTEN` serves only `GET /healthz` on a plain address, `503` while the tailnet node is not `Running`. `fly.toml` sets it to `:9001` and checks it.
  - funnel-ingress: the grace period of its Fly check is 60 s, so a slow tailnet login at start does not fail it.
  - `scripts/smoke-test.sh`: after an upgrade, it checks that every bridge is in sync and passes its self-test, makes a test device, checks its subscription through `link_host`, revokes it, and checks the public paths.
- Fleet view (#195). node-control has a Fleet page (`/fleet`) and `GET /fleet.json` (Overview view permission). They show the version and state of node-control, headscale, the funnel ingress, every bridge (agent, xray, sync) and the tailscale client of every node, compared with the pin. The report lists problems: a part that does not answer, an active bridge offline or out of sync, a funnel ingress that does not report, a server (tagged node) on a tailscale older than the pin. It is read only. The tailscale versions come from node-control's own tailnet node, so nothing is sent to the nodes.
- `scripts/fleet-check.sh` (and `make fleet-check` in a site repo, also part of `make verify`): the fleet report as a short table. It exits 1 when node-control reports a problem.
- funnel-ingress reports its build version to node-control (`build_version`) and prints it with `--version`.
- ingress-agent reports its build version and its xray version in `GET /v1/info` (`version`, `xray`), and prints its version with `--version`. These fields are not in the bridge fingerprint, so an agent upgrade needs no new approval. The `ingress-agent` role stamps the version (repo VERSION plus the last commit that changed the agent) and prints "old -> new" when it changes.

## 0.15.3 - 2026-11-10

### Fixed

- node-control self-enrolment: a sign-in on a bridge front whose host is not `link_host` failed with 400 (#270). The redirect URL of the identity provider is on `link_host`, but the sign-in cookie was set on the front's host. Now `/me`, `/oidc/login` and `/i/<token>` on another host send the browser to the same page on `link_host` first, so the sign-in starts and ends there. No change at the identity provider.

## 0.15.2 - 2026-11-10

### Fixed

- The example policy `examples/compose/control/config/acl.json` now has the rules that a bridge needs, with tests (#259): `tag:ingress` to its exit node, to `autogroup:internet` and to `tag:node-control:8081`, and `tag:node-control` to `tag:ingress:9000`. Before, a bridge that followed the example could not reach the internet through its exit node: its clients connected and got no reply. The `tailscale-userspace-socks` role now sends one request through the SOCKS port after it selects the exit node, and fails with the cause when the request fails (`socks_egress_check`, default `true`). `make test-bridge-policy-e2e` checks the rules on a real headscale.
- The public enrolment paths are in one file, `enroll-paths.caddy` (#260). The `reality-ingress` front and the edge of `examples/compose/control` import it. Before, each kept its own list, and a site that had copied the example Caddyfile before 0.15.0 had no `/i/*` and `/sub/<secret>/<format>`: these links answered 404. A node-control test fails when the file and the public routes differ, and `make lint` fails when the compose copy differs from the role's file.
- `examples/compose/control`: `scripts/policy-apply.sh` applies a changed `config/acl.json` safely (#261). It checks the file in the running headscale against the live users and nodes (without the `tests` block), stops on a failure, then loads the policy with `SIGHUP`. It makes a new container when the bind mount still shows an old file, and restarts headscale when only a `tests` entry blocks the `SIGHUP` load. `--check-only` runs only the check. The README ("Change the policy") explains the traps: `docker compose up -d` does not load a changed policy, a new file can stay invisible to the container, and a policy that passes CI can stop headscale at its next restart. `make test-policy-apply-e2e` checks it.
- node-control self-enrolment: `/me` no longer makes a second headscale user for a person who already has one (#253). Before, a person who had logged in through the OIDC login of headscale got a second user `oidc-<hash>` with the same email, and headscale did not start again when the policy named the person by email. Now the first device reuses, in this order: the user with the provider ID `<OIDC_ISSUER>/<subject>`, the user `oidc-<hash>`, or the one user with the person's email when the ID token says `email_verified: true`. More than one user with that email: node-control refuses the device and says why. The OIDC database gets an `email_verified` column at start.
- node-control console: the Devices table, the tailnet grants and People show the email of a self-enrolled owner, not `oidc:<subject>` (#257). `GET /enroll/devices` gives `owner_email` for such owners. The identifier is in the cell title, and a long owner no longer widens the table. The invitation form no longer asks for a device name: the device is named after the part of the email before the `@`. The API still takes `device_name`.

### Security

- ingress-agent: xray no longer looks up client destinations with the resolver of the bridge network. `IPOnDemand` routing resolves every domain that a client goes to (also the sniffed TLS/HTTP name). Before, xray had no `dns` section, so it used the system resolver of the bridge host, and the bridge network saw every name that `exit` and `auto` clients used. A poisoned answer could also send a name to the wrong outbound. The agent now writes a `dns` section (tag `dns-internal`) and sends its queries through `via-exit`. The servers are `INGRESS_EXIT_DNS` (role variable `ingress_exit_dns`; default `https://1.1.1.1/dns-query`, `https://1.0.0.1/dns-query`). Only names on the direct geosite lists use the system resolver. A `dns` section in the base config is replaced. Clients of mode `direct` now get their addresses from these servers too, so their lookups fail while the exit node is down.

## 0.15.1 - 2026-11-09

### Fixed

- node-control: `ENROLL_PUBLIC_LISTEN` (optional, `host:port`) serves the public enrolment pages (`/e/`, `/sub/`, `/me`, `/oidc/*`, `/i/*`) also on a plain TCP address, not only on the tailnet port 8081 (#250). Before, the TLS edge of `examples/compose/control` could not reach node-control (`connection refused`), so a control host could not serve `link_host` itself. The admin app stays tailnet-only. `examples/compose/control` sets `ENROLL_PUBLIC_LISTEN=:8081` on the compose network; the port is not published.

## 0.15.0 - 2026-11-09

### Added

- node-control self-enrolment: bound invitations (#241). An administrator invites one email address on the Devices page (Invitations section, `POST /enroll/invites`, needs `admin` on `enroll`). The link `https://<link_host>/i/<token>` signs the person in and makes one device only when the verified email of the account is the invitation's (by default the ID token must have `email_verified: true`; `OIDC_INVITE_REQUIRE_VERIFIED=false` also accepts a token without the claim). A failed attempt leaves the invitation usable. Withdraw one that made no device with `POST /enroll/invites/{id}/revoke`, also while a sign-in uses it. Invitations are stored in `OIDC_DB`, as token hashes. `OIDC_INVITE_ONLY=true` turns off the "Add a device" form of `/me`. The default is `false`, so a running site does not change.
- node-control self-enrolment: an app picker (#241). The person now picks the relay app after the device is made, on `/me/devices/{id}`: one import link per app, for the platform of the browser, with the site's store links. **Add to an app** in the device list opens it again. `enroll.json` takes an optional `clients` list (the apps, their order and their store links per platform); without it every app is shown. `ENROLL_CLIENT_ICON_DIR` gives optional app icons (this repository ships none).
- node-control enrolment: Shadowrocket and Stash in the client catalog (#241), also for devices that an operator makes. `/sub/<secret>/<format>` serves any profile format (`sing-box`, `clash`, `stash`, `uri`) for every device; `/sub/<secret>` is unchanged. `stash` is the Clash profile with Stash's field names, `uri` a base64 list of `vless://` and `hysteria2://` share links.

- `exit-node-vm/openstack` (and `selectel`): `tags` and `metadata` inputs (#227). `tags` go on the instance, port, network, subnet, router, security group and floating IP; `metadata` on the instance and the boot volume. The defaults set nothing, so an existing stack plans no change.
- `exit-node-vm/openstack` (and `selectel`): `authkey_from_secret` reads the auth key at first boot from a Barbican secret, not from user data (#224). Terraform makes an application credential that can only `GET` that secret's payload (`authkey_secret_ref`, `keystone_auth_url`, optional `authkey_credential_expires_at`; output `application_credential_id`). The bool is decided at plan time, so a secret made in the same apply plans. Revoke the credential after the first boot.

### Changed

- node-control self-enrolment: the OIDC callback must come back to the browser that started the sign-in (the state is also kept in a `__Host-hl_flow` cookie). A callback URL opened in another browser gets 400 and signs nobody in.
- node-control `/me`: the "Add a device" form no longer asks for the relay app; the app picker that follows does (#241). The tailnet key shows one time, on that page. The old form field `client` is still accepted.
- `reality-ingress`: the Caddy front also proxies `/sub/<secret>/<format>`, and with `enroll_self_service: true` also `/me/devices/<id>`, `/me/icons/<app>` and `/i/<token>` (#241). Run the role on each bridge before people use the app picker: an older front answers 404 to these links. `examples/compose/control` proxies `/i/*`.
- `funnel-sidecar`: a test now shows the recovery of #238. The registration API accepts the PUT and does not answer for some rounds. Each request stops after 15 s, the sidecar tries again with backoff, and the route comes back with no restart. The behavior did not change: 0.10.0 added it (`FUNNEL_UNREACHABLE_EXIT`).

## 0.14.0 - 2026-11-09

### Added

- `exit-node-vm/openstack` (and the `selectel` wrapper) can make a Reality + Hysteria 2 bridge (#235): `extra_tcp_ingress_ports` and `extra_udp_ingress_ports` (a bridge sets `[80, 443]` and `[443]`), `advertise_exit_node = false`, and `image_id` to pin one image. The README has a bridge recipe and a Debian 13 section (Selectel `Debian 13 (Trixie) 64-bit`, login user `debian`). `exit-node-vm/oci` also has `extra_udp_ingress_ports`. `examples/private-repo` has a bridge module, inventory group, `host_vars` and play. With the defaults, the plan and the user data of existing nodes do not change. `BRIDGE=1 make test-ansible-os IMAGE=debian13` checks a bridge with no exit routes.
- node-control `aws` provider: with no `region` in the node block and no `AWS_REGION`, the host's own region from IMDSv2 is the default (#220). It is looked up once, with a 2 s limit, so a host off EC2 is not slowed down. The error for a node with no region now names all three ways. `AWS_REGION` is in `examples/compose/control/node-control.env.example`.
- `mk/site.mk` and `scripts/deploy-fly.sh` (#194). A site repo includes `vendor/headlamp/mk/site.mk` and sets only its values (`FLY_APPS`, `NODE_CONTROL_URL`, paths). Targets: `deploy-<app>`, `plan-deploy-<app>`, `deploy-all`, `tf-plan`/`tf-apply`/`tf-save`, `ansible-site`/`ansible-check`, `bump-tailscale-version` (now also deploys the Fly exit node), `policy-*`, `tasks-*`, `rotate-api-key-check`, `submodule-check`, `verify`. `deploy-fly.sh` runs from any directory of the site repo, refuses a dirty submodule or a checkout that differs from the pin, and passes `VERSION` and `TSVERSION` from the pins to the apps that declare them. `make test-site-mk` tests it.
- `make deploy-headscale` (`scripts/deploy-fly.sh`) takes a Fly volume snapshot first, waits until it is created and prints its ID (#197). When the snapshot fails, it does not deploy. `NO_SNAPSHOT=1` skips it, and `SNAPSHOT_APPS` lists the apps that get one (default `headscale`). `scripts/fly-snapshot.sh <app> [volume]` does the same alone. `make test-fly-snapshot` tests it.
- `scripts/fleet-run.sh` (#199), used by `make ansible-site` and `make bump-tailscale-version`: it probes the nodes first (`PROBE_TIMEOUT`, default 15 s) and runs the playbook only on the nodes that answer. A stopped on-demand node or a node with no cloud capacity no longer blocks the run. It ends with `done: ...` and `pending: <node> (reason)`, and writes the pending nodes to `.fleet-pending`. `EXCLUDE=n1,n2` skips nodes, and `ONLY_PENDING=1` retries the pending ones. Exit 2 means some nodes are pending. `make test-fleet-run` tests it.
- `exit-node-vm/aws`: `authkey_from_secret` (bool). Set `true` when the auth key secret is made in the same stack (#222). Its ARN is then unknown at plan time, and the plan failed with "Invalid count argument". The default follows `authkey_secret_arn`, so existing callers do not change.
- `exit-node-vm/aws`: `state_parameter_name` keeps the tailscaled state in SSM Parameter Store (#213). A node-control stop and start (a new instance, ADR 0001) is then the same headscale node, with the same id, name and IPs, and no stale offline node is left. The node role can read and write only that parameter. `state_kms_key_arn` sets a customer managed key. A node with a stored state does not use the auth key again. `make test-ssm-state-e2e` and `make test-ssm-state-vm-e2e` test it with headscale and LocalStack.

### Changed

- Docs: `REDIS_URL` needs a percent-encoded password (#217). Self-enrolment with OIDC (`/me`) needs at least one bridge in `ENROLL_CONFIG` (#219). In `examples/compose/control`, start node-control within 1 hour of its pre-auth key, and how to check and make a new key (#218).

### Deprecated

- `examples/private-repo/fly/deploy.sh` is now a wrapper of `scripts/deploy-fly.sh` (#194). Use `make deploy-<app>`.

### Fixed

- `examples/compose/control`: while `ENROLL_DOMAIN` or `FUNNEL_DOMAIN` is not set, the edge gives the reserved `.invalid` site a local certificate (`tls internal`), so Caddy no longer retries ACME for it without end (#216). `compose.yaml` sets `ENROLL_TLS` and an empty `FUNNEL_DNS` for that. A real name gets Let's Encrypt as before.
- node-control: a `REDIS_URL` that does not parse now gives an error that says why (a password with `/`, `?`, `#` or `@`, as base64 often has) and how to percent-encode it, still with no part of the URL (#217).
- `control-host/aws` tags the root volume in the launch request and the primary network interface just after the launch (#225). `exit-node-vm/aws` (with `tags`) also tags the network interface in the launch request. A deployer that may create resources only with the site tags can now launch. The plan of an existing host shows the new root volume and network interface tags, in place.

## 0.13.0 - 2026-11-08

### Added

- `UPGRADING.md` lists, for each release from 0.10.0, what a site repo must change (#193). `scripts/check-release.sh` refuses a tag when `UPGRADING.md` has no section for its version. The wiki publishes it as `UPGRADING`.
- Dependabot opens update PRs for the Go modules, the base and compose images, the Terraform providers and the GitHub Actions. tailscale and headscale are not in it: their pins move together.
- `control-host/aws`: variable `metadata_hop_limit` (default `1`, 1 to 64) for the IMDSv2 hop limit (#204). Set `2` so that node-control on the compose bridge network can use the instance role with its `aws` provider. The default plan does not change.
- `exit-node-vm/aws`: the node can read its auth key at boot from Secrets Manager (`authkey_secret_arn`) with its own instance role (#203). The key is then not in the Terraform state, the user data or the launch template. New optional inputs: `authkey_kms_key_arn`, `enable_ssm`, `iam_path`, `iam_permissions_boundary`, `tags` (also on the group, the instances and the volumes), `tailscale_version` (signed apt repository, held), `vpc_id`, `subnet_ids`. `ssh_public_key` and `tailscale_authkey` are now optional. Set exactly one of `tailscale_authkey` and `authkey_secret_arn`.
- Rule for releases before 1.0.0 (#200): a new feature that opens a port, changes an access rule or adds a protocol is off by default. `make check-feature-defaults` (part of `make lint`) fails on a new `<name>_enabled: true` Ansible role default that is not in `scripts/feature-defaults.allow`. See "New features before 1.0.0" in `VERSIONING.md`.
- `make release-preflight` (`scripts/release-preflight.sh`, #192): before a tag, it runs every Ansible role in check mode in a systemd container, builds every image, and builds each app with the example overlay in `examples/private-repo/fly/` and starts its `fly.toml` process commands, also those of the previous release. New example overlay `examples/private-repo/fly/headscale/fly.toml` (process `app = "serve"`).

### Changed

- `exit-node-vm/aws`: the launch template requires IMDSv2 (hop limit 1) (#203). The plan of an existing node shows a new launch template version. The running instance stays until the next start.
- `reality-ingress` takes xray, its geodata and Caddy from the official images, pinned by digest (`ghcr.io/xtls/xray-core`, `docker.io/library/caddy`), not from the GitHub release CDN (#182). The control host pulls only the needed layers with the role's `files/oci-extract.py` (Python standard library; no docker, skopeo or crane on the control host or the bridge VM) and checks the sha256 of each file. New variables `xray_image`, `xray_image_sha256`, `caddy_image`, `caddy_image_sha256` with defaults; `xray_geodata_files` has a default and its `url` is optional. `xray_version`, `xray_sha256`, `caddy_version`, `caddy_sha256` are no longer required. A site that set only the versions and archive sha256 values now gets the image pins, and those values are ignored. To keep the archive downloads (for example from a mirror), set `xray_url` with `xray_sha256` and `caddy_url` with `caddy_sha256`; the URL defaults are now empty. The control host needs access to `ghcr.io` and `registry-1.docker.io`.
- `reality-ingress` and `tailscale` support `aarch64` nodes (#178): they use the arm64 image manifest or `.deb`. `xray_image_sha256` and `caddy_image_sha256` (new in this release) are maps by architecture: `{amd64: <sha256>, arm64: <sha256>}`.

### Fixed

- All six Ansible roles pass check mode and a real apply in the OS matrix on Ubuntu 26.04 Server, Ubuntu 26.04 Minimal and Debian 13 (#178). Check mode on a fresh host no longer fails in `task-runner` (owner of the state directory before the user exists) and in `tailscale` (`sysctl` before `procps` is installed). `tailscale` no longer fails when `AutoUpdate.Apply` is null on a fresh node. `make test-ansible-os` uses the native architecture of the docker engine (`ANSIBLE_OS_PLATFORM` forces one).
- The `reality-ingress` preflight error for Hysteria 2 now says that `hy2_enabled` is on by default, which UDP port it opens, and that `hy2_enabled: false` turns it off (#200).
- `reality-ingress` keeps the pulled and downloaded files in a control-host cache, `reality_ingress_cache_dir` (default `~/.cache/headlamp/reality-ingress`), keyed by sha256 (#198). Each cached file is hashed again on every run. A run with nothing to do now shows `changed=0`, and `--check` shows only the real changes on the host (it also checks the binaries and geodata on the host, which it skipped before).

## 0.12.0 - 2026-11-08

### Added

- `make test-ansible-os IMAGE=<ubuntu-minimal|ubuntu-server|debian13>` runs each Ansible role in check mode and then for real in a throwaway systemd container, with a real headscale (#170). Each role README has a "Supported systems" part.
- Each release publishes the Helm charts to `oci://ghcr.io/valentinalexeev/headlamp/charts`, with the release version (#158).
- CI runs more checks on each PR: the tailscale and headscale pins (#150), the Ansible role tests, `make lint-go` for new Go code, `make vulncheck` and `make lint-config` (#160). A weekly workflow opens an issue when a newer tailscale or headscale is out.
- Helm chart `charts/tailnet-connector` (#103): a subnet router for one Kubernetes cluster, so tailnet devices reach its Service and Pod ranges. One userspace tailscale replica joins with an ephemeral tagged key from a Secret, advertises `connector.routes`, and keeps its state in a Kubernetes Secret; its Role can touch only that Secret. headscale approves the routes through `autoApprovers.routes` for the connector tag. Optional, off by default: serve proxies (`funnel-sidecar` in serve mode, #117), one Deployment per node-control service. New image `tailnet-connector` (tailscale at `TAILSCALE_VERSION`, from the official static tarball); the chart `appVersion` is in `make check-tailscale-pins`. `make test-k8s-connector` runs helm lint and kubeconform; `make test-k8s-connector-e2e` runs it in kind against the pinned headscale.
- node-control has an Access page (`/admin`) to change roles and grants in the console (#123). It is on when `ADMIN_DB` (SQLite) or `REDIS_URL` is set. Grants from `ADMIN_USERS`, `ADMIN_CONFIG` and the old lists still apply and are locked on the page, so they work as break-glass owners. Nobody can change their own grants or give more than they hold. Every change goes to a change log. Import and export use the `ADMIN_CONFIG` format. A new permission feature `admin` gates the page; only `owner` has it, and `*.level` does not include it.
- Tailnet grants through a bridge, phase 2 (#139). A bridge with `"tailnet_access": "grants"` gives each device only the tailnet targets it holds. Targets are named sets of ACL destinations in `enroll.json` (`tailnet_targets`) or in the console. A grant goes to a device or to an owner (all their devices, also later ones); a `group:<name>` grant is stored but "not resolved" until OIDC groups are known (#102). Devices with the same targets form a grant group with its own tailnet identity on the bridge (`tag:ingress-g-<8 hex>`), so the headscale ACL is the real limit; at most 8 groups per bridge. A group has no tailnet route until the bridge has its SOCKS instance (deny by default). node-control generates one ACL rule and one `tagOwners` entry per group; `GET /enroll/tailnet-acl` shows the diff and `POST` applies it as one confirm-or-revert change. The bridge page has the mode selector (`off`, `all`, `grants`), the targets, the group status and the ACL preview; the Devices page has a Tailnet section with check boxes for device and owner grants. Changes need `enroll.admin` and go to the audit log. "Convert to grants" moves a bridge from `all` without a change in access. To provision a group: add it with its tag key to the new `socks_grant_groups` of the `tailscale-userspace-socks` and `reality-ingress` roles and run the playbook. The ingress agent accepts a group id as `tailnet` and routes it to `via-tailnet-<id>`. `make test-tailnet-access-e2e` also runs the grants matrix over VLESS and Hysteria 2.

### Deprecated

- `"tailnet_access": "all"` (#139). It keeps working in 0.x. Use `"grants"`, or "Convert to grants" on the bridge page.

### Changed

- CI: the gitleaks secret scan runs the official `ghcr.io/gitleaks/gitleaks` image, pinned by digest, and the Hysteria 2 e2e bridge takes xray from the official `ghcr.io/xtls/xray-core` image. Before, both downloaded release files from the GitHub release CDN, which gave HTTP 504 for hours and failed CI.
- `control-host/aws` uses Ubuntu 26.04 Minimal by default (was Ubuntu 26.04 Server) (#171). New input `image_flavor`, default `minimal`. Set `server` to keep the old image. New input `ami_id` sets any other AMI. The instance ignores AMI changes, so a running host is not replaced.
- CI runs on `ubuntu-26.04` runners.
- The exit-node VM modules use Ubuntu 26.04 "resolute" by default where the cloud publishes an image (#164). Running VMs are not replaced. Each module keeps an input to pin the old image:
  - `aws`: new input `ubuntu_series`, default `resolute-26.04` (was a fixed `noble-24.04`). New input `image_flavor`, default `minimal`: the module uses the Canonical Ubuntu Minimal AMI (fewer packages and services, no snapd). New input `ami_id` sets any other AMI. To keep the old image, set `ubuntu_series = "noble-24.04"` and `image_flavor = "server"`.
  - `openstack` and `selectel`: `image_name` default is `Ubuntu 26.04 LTS 64-bit` (was `Ubuntu 22.04 LTS 64-bit`). To keep the old image, set `image_name = "Ubuntu 22.04 LTS 64-bit"`.
  - `yandex`: new input `image_family`, default `ubuntu-2604-lts`. `image_id` is now optional and wins when set, so a stack that sets it keeps its image. The VM now ignores image changes, so a newer image does not replace it.
  - `oci`: `ubuntu_version` default is `26.04 Minimal` (was `24.04`). New input `ubuntu_version_fallback`, default `24.04 Minimal`, is used when OCI has no image of `ubuntu_version`. To keep the old image, set `ubuntu_version = "24.04"`.
  - `cloudru`: unchanged at `image_name = "ubuntu-22.04"`, because no public source confirms a 26.04 image in Cloud.ru Evolution.

### Fixed

- Ansible roles on minimal images (#170): `route-provisioner` installs `cron` (Ubuntu Minimal and Debian 13 have no `crontab`); `tailscale` installs `procps` for `sysctl`, starts `tailscaled` after the install, and its check mode no longer fails on a host without tailscale.
- `make vulncheck` pins govulncheck v1.9.0. v1.1.4 stopped with a panic on Go 1.27 code (`unexpected expr: *ast.KeyValueExpr`), so the check failed on a clean machine.
- `apps/exit-node/install.sh` rejected Ubuntu noble and resolute, because it had a fixed list of codenames (#164). It is now synced with the upstream Tailscale script, which asks the package server instead.

## 0.11.0 - 2026-11-07

### Added

- `terraform/modules/control-host/aws` has two optional inputs, `iam_path` and `iam_permissions_boundary` (#148). They let the module run in accounts that allow new roles only under a fixed path and with a boundary. The defaults keep the plan of an existing host unchanged.
- The node-control console shows the headlamp version it runs (for example `v0.10.0`) at the foot of the sidebar, or in the top bar of the compact console. The start-up log has it too. The image takes it from the `VERSION` file; a local build shows `dev`.

### Changed

- Every tailscale client in the repo is now 1.104.5, and the pins agree (#145). This covers `TAILSCALE_VERSION` (was 1.102.2), the exit-node image, the Ansible `tailscale` role default (was 1.98.10) and the embedded `tailscale.com` module of node-control and funnel-ingress (was 1.98.10). 1.104.4 fixes security issues in Tailscale SSH, Serve and Funnel. The node-control and funnel-ingress images now build with Go 1.27.3, which `tailscale.com` 1.104 needs. `scripts/check-tailscale-pins.sh` (`make check-tailscale-pins`) fails when one pin differs from `TAILSCALE_VERSION`. The Ansible `tailscale` role holds the package and turns off self-update (`tailscale_pin_version`, default `true`), so the pin is the only source of the version.

### Fixed

- The `ingress-agent` Ansible role no longer fails its preflight on every bridge (#144). In 0.10.0 it still looked for the removed Python agent (`app/main.py`), so no bridge could install the Go agent. It now checks `go.mod` and `cmd/ingress-agent`. `make test-ansible-roles` runs the role checks with real ansible against the real tree.

## 0.10.0 - 2026-11-07

### Added

- Serve page in the console (#129). `/serve` shows the zone, the CA fingerprint and download, the headscale split lines, and each service with its state, keys, expiry and proxies. It has the same design and controls as the other pages. A `serve.admin` user can add a service, add a key, retire the old key and delete a service (with the name typed). A new key shows one time, with a sample `funnel-sidecar` environment. Viewers see no admin controls. Changes go to the Activity page, without the key. The Overview page shows a service with no online proxy, and a key that expires within 14 days or has expired. Services show in the search. The console demo has Serve fixtures, and a new `viewer` scenario.
- Hysteria 2 beside VLESS Reality (#110). A bridge now also serves Hysteria 2 on UDP, as a second inbound of the same xray (`hy2-in`, xray 26.9.9 or later). The ingress agent adds every credential to both inbounds, so the modes, the block of private and tailnet ranges, and the statistics are the same. Salamander obfuscation is on by default (`hy2_obfs_password`), and the certificate is Caddy's HTTP-01 certificate for the bridge host. node-control adds a `hysteria2` outbound for each mode to the sing-box and Clash profiles (`hy2_port` in `enroll.json` or `/v1/info`, password from `HY2_OBFS_<NAME>`). Each mode becomes a group of the two, so a client falls back to VLESS where UDP is blocked. A bridge that adds `hy2_port` has a new fingerprint and needs a new approval. A mixed set works: bridges with and without Hysteria 2. `make test-hysteria-e2e` runs the full flow in Docker with real sing-box and mihomo clients. Known upstream issue: stock sing-box 1.14 cannot use VLESS Reality with xray 26.9.8 or later (SagerNet/sing-box#4520); its Hysteria 2 outbound works.
- Funnel DNS automation (#127). The edge gets a certificate for each funnel host on demand (`FUNNEL_DNS=ondemand`, the new default). Before it asks the CA, it asks funnel-ingress whether the host is a live route (`/.well-known/headlamp/tls-ask`), so a client cannot make it request other names. With `FUNNEL_DNS_PROVIDER` (`route53` or `cloudflare`), node-control writes the one public record `*.<FUNNEL_PUBLIC_DOMAIN>` and puts it back if it changes. A new namespace needs no DNS or certificate step, and the funnel page shows the record status in place of the checklist. Fly.io keeps the manual checklist. `make test-funnel-tls-e2e` runs the edge against a local ACME server.
- Serve (#117): tailnet-only names with HTTPS for services behind a proxy, like `tailscale serve`. A service is one name in `SERVE_ZONE`, exact (`grafana.svc.example.com`) or a wildcard for an ingress controller (`*.apps.svc.example.com`), plus a reusable ephemeral pre-auth key that node-control creates. Every proxy of the service joins with that key. node-control learns the service from the key that headscale reports for the node, so a proxy sends no name and can get a certificate only for its own service. node-control answers DNS for the zone on its tailnet address. headscale sends it the zone with `dns.nameservers.split`, and the zone must be outside the MagicDNS base domain. Each name answers the online replicas of its service. Certificates come from your CA, or from a self-signed CA whose key is sealed with `NODE_CONTROL_STATE_KEY`. Keys rotate with two keys at a time. funnel-sidecar gets a serve mode (`FUNNEL_SERVE_URL`). `make test-serve-e2e` runs it against a real headscale. See "Serve module" in the node-control README.
- Central nodes on AWS (#41). The new module `terraform/modules/control-host/aws` builds one EC2 host with Docker. The host gets an encrypted data volume with daily snapshots and a network load balancer. The load balancer passes 443/tcp, 80/tcp and 3478/udp through and keeps the client address, so TLS ends on the host. The security group opens only those ports. The instance role gives SSM access and, if you ask for it, DNS-01 on one Route 53 zone. `examples/compose/control/` runs headscale, node-control and an optional funnel-ingress from the published images, pinned by digest. Their config is mounted read-only, and a Caddy edge gets the certificates: HTTP-01 for fixed names and Route 53 DNS-01 for funnel wildcards. The README is the guide: first start, funnel, enrolment, AWS, backups and restore, upgrades, key rotation. `make test-control-host-aws` runs plan checks against a mock provider. `make test-compose-control` runs the compose files on local Docker; a client then joins through the TLS edge and reaches node-control.
- node-control admin roles (#122). Every admin route needs a permission (a feature at `view`, `operate` or `admin`), and the server refuses to start if a route has none. Built-in roles are `viewer`, `operator` and `owner`. `ADMIN_USERS` names owners. `ADMIN_CONFIG` is a mounted file with custom roles and grants. `POLICY_ADMIN_USERS`, `FUNNEL_ADMIN_USERS` and `TASKS_ADMIN_USERS` keep working, as admin of their feature. Before, the overview, nodes and enrolment pages had no user check: anyone the tailnet ACL admitted could start and stop nodes. With an admin configured, they now need a role. With none, the console stays open as before and logs a warning; this mode is removed in 1.0.0. See "Admin roles" in the node-control README.
- node-control controls Yandex nodes in a separate cloud installation: `YANDEX_API_ENDPOINT` and `YANDEX_IAM_ENDPOINT` for all nodes, or `endpoint`, `iam_endpoint` and `folder_id` in one node's `nodes.json` block. Each installation gets its own IAM token. The `exit-node-vm/yandex` README shows how to point the module at such an installation.
- Generic OpenStack support (#101). The module `exit-node-vm/openstack` replaces `exit-node-vm/selectel` and gains `external_network_name` (default `external-network`). `exit-node-vm/selectel` stays as a wrapper with `moved` blocks, so existing root stacks plan no change. node-control accepts the provider name `openstack` (`tag:cloud-openstack`, an `openstack` block), and `selectel` still works. Other OpenStack clouds: the operator declares them in `OPENSTACK_CLOUDS` (`NAME=https://keystone`), and a node block names one with `"cloud"`. That node signs in with the cloud's own `NAME_*` credentials. Tokens and cached ids are kept per cloud, and the Selectel password is never sent there.
- node-control `aws` provider: start, stop and status of EC2 exit nodes, found by the `Name` tag (`tag:cloud-aws`). A node in an Auto Scaling group, as `exit-node-vm/aws` creates, is stopped by scaling the group to 0 and started by scaling it to 1 (ADR 0001). Credentials come from the standard AWS chain; the README has a least-privilege IAM policy.
- `exit-node-vm/aws` tags the group and its instances `headlamp-exit-node=true` for that policy, and ignores drift in `desired_capacity` and `min_size`, so a node stopped from node-control stays stopped after `terraform apply`. The role that applies the module needs `autoscaling:CreateOrUpdateTags` for the new tag.
- Run the published images with site config mounted at runtime, with no rebuild or overlay: `HEADSCALE_CONFIG` and `HEADSCALE_POLICY_PATH` for headscale, the new `DIRECT_HOSTS_FILE` for the exit node, `NODES_CONFIG` and `ENROLL_CONFIG` for node-control. Without them the images use their placeholders, as before. See `docs/images.md`.
- `EXIT_NODE_HOSTNAME` sets the tailnet name of the exit-node image (default `ams`, as before).
- funnel-ingress behind any load balancer: `FUNNEL_CLIENT_IP_HEADER` chooses the header with the client address (`X-Forwarded-For` is read as a chain) and `FUNNEL_TRUSTED_PROXIES` limits which peers may set it and `X-Forwarded-Proto`. The default keeps `Fly-Client-IP` from every peer, as before.

- Tailnet access through a bridge (#132). A bridge with `"tailnet_access": "all"` in `enroll.json` gives every client a tailnet grant. The agent then sends the tailnet addresses of these clients to the new outbound `via-tailnet`, the bridge's tailscaled SOCKS port. Other private ranges stay blocked. node-control writes one ACL rule (`ENROLL_INGRESS_TAG` to `ENROLL_TAILNET_DST`) through the policy console with `POST /enroll/tailnet-acl`, and an admin confirms it. `make test-tailnet-access-e2e` checks this for VLESS and Hysteria 2, for granted and ungranted bridges, and for allowed and denied hosts.

- Self-enrolment with OIDC (#102). People sign in with the identity provider at `https://<link_host>/me` and add their own devices. One enrolment gives a relay device and a one-time tailnet key for a headscale user of that person. The People section of the Devices page locks a person: no sign-in, all relay devices revoked at once on every bridge, and their tailnet nodes expired. The app also checks each person again at the identity provider and locks a person whom the identity provider refused or removed from the allowed groups. `make test-oidc-e2e` checks this with dex, headscale, a bridge and real clients.

### Changed

- The ingress agent is now Go (#133). It has the same HTTP API, environment variables and files, so node-control and a running xray see no change. It is one static binary with no runtime on the bridge. Measured on Linux: idle memory dropped from about 52 MB to about 12 to 14 MB, with about 16 to 18 MB at 1,000 credentials. Start-up to the first answer takes about 60 ms, and it needs about 6 MB on disk in place of 79 MB. The `ingress-agent` role builds it on the control host for the bridge's architecture (Go 1.26 or later there), installs `/usr/local/bin/ingress-agent`, and removes the old Python tree. CI checks the budget with `scripts/test/ingress-agent-budget/budget.sh`. The new variable `AGENT_LISTEN` sets the listen address, and the role's wrapper sets it to the tailnet IPv4.
- Docs no longer present Fly.io as the reference platform (#135). The README, `CLAUDE.md`, `docs/images.md` and the node-control and funnel-ingress READMEs list three ready targets for the central nodes, with none as the default. These are AWS (`terraform/modules/control-host/aws` with `examples/compose/control/`), any Docker host (the same compose files) and Fly.io. The Fly.io steps stay as one option.

- The components moved out of `apps/fly/`: `apps/headscale`, `apps/node-control`, `apps/funnel-ingress`, and `apps/fly/exit-ams` is now `apps/exit-node` (#119). The Go module paths change to `github.com/valentinalexeev/headlamp/apps/<component>`. Image names do not change. To migrate a private site repo: replace `vendor/headlamp/apps/fly/` with `vendor/headlamp/apps/` in your scripts and CI, and rename your overlay `fly/exit-ams/` to `fly/exit-node/` (`fly/deploy.sh exit-node`). The wiki page `exit-ams` is now `exit-node`.
- The manuals no longer assume Fly.io. They state what each image needs from its host, and Fly.io is the reference platform. The exit-node manual has a checked `docker run` example. In Docker, forwarding must be set with `--sysctl`, because the container cannot set it. The node-control Funnel DNS checklist shows the `fly certs` steps only when `FUNNEL_INGRESS_HOSTNAME` is a `.fly.dev` name (or unset). For another edge, it names that edge and asks for a wildcard certificate.
- funnel-ingress ignores a client-address header that arrives twice and uses the peer address, where it used the first value before. A correct edge sets the header once, so only a forged request sees the difference.
- The wiki also publishes every component, Ansible role and Terraform module manual (for example the funnel-ingress manual as `funnel-ingress`), with a sidebar that lists all pages.

### Deprecated

- The node-control provider name `selectel` (`tag:cloud-selectel`, a `selectel` node block) and the Terraform module `exit-node-vm/selectel`. Use `openstack` and `exit-node-vm/openstack`. They will be removed by 1.0.0.

### Security

- The admin JSON answers of the enrolment, funnel, policy and tasks modules keep HTML escaping (`<`, `>` and `&` as `\u003c` and so on). An answer that echoes request text cannot carry markup (code scanning alerts 6 and 7, #141).
- node-control no longer guesses the type of an answer without a `Content-Type`, and sends `X-Content-Type-Options: nosniff`. Before, an untyped answer that started with markup got the navigation shell and was sent as HTML (#108).

## 0.9.0 - 2026-11-05

### Added

- Image publishing to GHCR for each component, rebuilt only when its source changes.
- Publication of the documentation to the GitHub wiki when a release is tagged.
- A `ci` workflow: commit subjects, secret scan, shell lint and script tests, Terraform module validation and Ansible syntax on every PR.
- A `linux/arm64` build of the `funnel-sidecar` image. The Kubernetes examples use the published image.
- A release policy with checks on PR titles and release tags.
- A redesigned node-control admin console, with an audit log of device, bridge and node actions.
- Acknowledging an attention item in the node-control console: it leaves the queue, counts and lamp until it changes meaning, expires or clears, and Activity records who did it. Needs the enrolment store.
- Bridge settings in `enroll.json`: `node` names the machine a bridge runs on, and `intermittent` makes an unreachable agent a notice instead of a risk.

### Changed

- Go modules use the repository path.
