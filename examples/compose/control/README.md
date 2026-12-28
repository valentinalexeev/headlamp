# Central nodes on one host with Docker Compose

This directory runs the central nodes of headlamp on one host: `headscale`, `node-control` and, as an option,
`funnel-ingress`. A Caddy container is the TLS edge in front of them. Use it on any Linux host with Docker. For AWS,
[`terraform/modules/control-host/aws`](../../../terraform/modules/control-host/aws/) makes the host (see "AWS" below).

```text
Internet -> load balancer (TCP 443, 80; UDP 3478, no TLS) -> host
              host: edge (Caddy, TLS) -> headscale :8080, node-control :8081, funnel-ingress :8080
                    headscale        <- UDP 3478 (STUN)
```

The load balancer does not end TLS. The edge on the host gets the certificates. One path thus works for headscale,
DERP and the funnel wildcards, and no cloud certificate service is necessary.

## What you need

- A Linux host with Docker and the compose plugin, and a data directory that is not lost when you replace the host.
- Public ports 443/tcp, 80/tcp and 3478/udp to the host. Port 80 is for ACME HTTP-01 and the redirect to HTTPS.
- A DNS name for headscale, for example `headscale.example.com`, that points at the host or at the load balancer.
- For `funnel-ingress` only: a public domain for funnel names, and API access to its DNS zone (see below).

## Files

| File | What it holds | In git? |
|---|---|---|
| `compose.yaml` | The services. Use it without a change. | yes |
| `caddy/Caddyfile`, `caddy/Dockerfile` | The TLS edge: one block for each public name | yes |
| `config/headscale.yaml`, `config/acl.json` | The headscale settings and policy, mounted read-only | yes, in your private repo |
| `scripts/policy-apply.sh` | Checks a changed policy against the live users, and loads it (see "Change the policy") | yes |
| `config/node-control/` | Optional `nodes.json`, `enroll.json` and `admin.json`, mounted at `/srv/app` | yes, in your private repo |
| `.env` | The image digests, the names and the data directory | no |
| `node-control.env`, `funnel-ingress.env` | The secrets of each app | no |
| `edge.env`, `caddy/secrets/` | Optional: the DNS credentials of the edge, for funnel only | no |

Copy this directory into your private repo. Make each `*.example` file into the file without `.example`, and fill it in.
The `.gitignore` here keeps `.env` and the `*.env` files out of git.

**CAUTION:** Docker Compose expands `$` in the values of the `*.env` files. A value without quotes, or in double
quotes, loses each `$name` part, with no warning. A password `ab$cdef1` reaches the container as `ab`. Put each
secret value in single quotes, for example `OS_PASSWORD='ab$cdef1'`. Compose keeps a single-quoted value as it is.
Or write each `$` as `$$`.

To see whether a secret reached node-control unchanged, compare the `credential fingerprint` line in its start log
(`docker compose logs node-control`) with the fingerprint of your value:

```sh
printf %s 'your value' | wc -c                    # the len= of the log
printf %s 'your value' | sha256sum | cut -c1-8    # the sha256= of the log
```

`make test-compose-env` checks the quoting rules on your docker.

## First start

1. Set `server_url` in `config/headscale.yaml` to `https://<your headscale name>`, and set `dns.base_domain`.
2. Set `HEADSCALE_DOMAIN` and `ACME_EMAIL` in `.env`.
3. Pin each image by version and digest in `.env`. To get the digest, run
   `docker buildx imagetools inspect ghcr.io/valentinalexeev/headlamp/headscale:<version>`.
4. Start headscale and the edge:

   ```sh
   docker compose up -d headscale edge
   ```

5. Make sure that `https://<your headscale name>/health` answers `{"status":"pass"}`.
6. Create a user and the keys for node-control:

   ```sh
   docker compose exec headscale headscale users create _svcs
   docker compose exec headscale headscale preauthkeys create -u <id> --tags tag:node-control -e 1h
   docker compose exec headscale headscale apikeys create -e 90d
   ```

7. Put the pre-auth key and the API key into `node-control.env`, and set `ADMIN_USERS` to your login.
8. Start node-control **within 1 hour** of step 6:

   ```sh
   docker compose up -d node-control
   ```

   WARNING: the pre-auth key of step 6 expires after 1 hour (#218). If node-control did not join in that time, it
   cannot join with the key in `node-control.env`, and its log shows an auth error. Check, and make a new key if it
   did not join:

   ```sh
   docker compose exec headscale headscale nodes list | grep node-control   # no line: it did not join
   docker compose exec headscale headscale preauthkeys create -u <id> --tags tag:node-control -e 1h
   ```

   After the first join, node-control keeps its identity in its volume (or Redis). It does not use the key again.

The node-control console is on the tailnet only, at `http://node-control/`. It has no public name.

## Funnel (optional)

1. Make a pre-auth key with `tag:funnel-ingress`, and put it into `funnel-ingress.env`.
2. Set `FUNNEL_CONFIG_URL` to the tailnet address of node-control.
3. Set `FUNNEL_DOMAIN` in `.env`. A service is then `<service>.<namespace>.<FUNNEL_DOMAIN>`.
4. Point one DNS record, `*.<FUNNEL_DOMAIN>`, at the host or the load balancer. A new namespace needs no new record.
5. Start it:

   ```sh
   docker compose --profile funnel up -d
   ```

### The edge and its certificates

The edge is a Caddy container. `caddy/Dockerfile` builds it from the official `caddy` image. It adds a DNS plugin
only when you ask for one. Caddy gets each certificate from Let's Encrypt with the ACME protocol, and renews it.

All names on the edge are public names on the internet. They are the headscale name, the enrolment name and the
funnel names. Let's Encrypt checks each name in one of two ways:

- HTTP-01. Let's Encrypt connects to the name on port 80, and Caddy answers. This needs only port 80 open and a
  public DNS record. It works on any host, in any cloud, with no plugin and no credentials.
- DNS-01, for a wildcard certificate such as `*.pdl.<FUNNEL_DOMAIN>`. Let's Encrypt does not accept HTTP-01 for a
  wildcard. Caddy must write a TXT record in the public DNS zone, through the API of your DNS provider.

**Funnel uses HTTP-01 by default (`FUNNEL_DNS=ondemand`).** Caddy gets a certificate for each funnel host at the
first TLS connection to it. Before it asks Let's Encrypt, it asks funnel-ingress whether the host is a live route.
funnel-ingress says yes only for `<service>.<namespace>.<FUNNEL_DOMAIN>` with a route. Thus a client cannot make the
edge request certificates for names that you did not publish. A new namespace or service needs no change on the edge.

The first request to a new host waits a few seconds for the certificate. Let's Encrypt limits the number of new
certificates for each domain each week. If you have many services, use one wildcard certificate for each namespace
instead (DNS-01, below).

### The funnel record

The edge needs one public record, `*.<FUNNEL_DOMAIN>`, that points at the edge. A wildcard also covers the deeper
names `<service>.<namespace>.<FUNNEL_DOMAIN>`. Add the record yourself, or let the edge keep it (#384).

**The edge can keep the record.** Set `FUNNEL_DDNS` in `.env` to the same DNS provider as `FUNNEL_DNS`, and add the
`dynamic_dns` plugin to `EDGE_DNS_PLUGINS`. The edge then uses the credentials that it has for DNS-01:

```sh
EDGE_DNS_PLUGINS="github.com/caddy-dns/googleclouddns@v1.1.0 github.com/mholt/caddy-dynamicdns@67d107a42c02"
FUNNEL_DNS=googleclouddns
FUNNEL_DDNS=googleclouddns
```

Run `docker compose build edge`. Each value of `FUNNEL_DDNS` is a file in `caddy/ddns/`: `route53`, `cloudflare`,
`googleclouddns` or `rfc2136`. The edge learns its public address from `FUNNEL_DDNS_IP_URL` (default
`https://api.ipify.org`), checks it every 5 minutes, and writes the A record only when the address changes. It
changes no other record of the zone.

**NOTE:** With `rfc2136`, the plugin reads the zone with a zone transfer before it writes. Allow the transfer for the
same key, for example in BIND: `allow-transfer { key <name>; };`.

In `node-control.env`, set `FUNNEL_DNS_CHECK=lookup` and `FUNNEL_INGRESS_HOSTNAME`, the public address of the edge.
node-control then needs no DNS credentials. It looks the record up every 10 minutes. The funnel page shows whether
the record points at the edge.

**Deprecated: node-control writes the record.** Set these values in `node-control.env` and node-control creates the
record. It checks the record every 10 minutes and puts it back if it changed. `FUNNEL_DNS_PROVIDER` will be removed
in a later release; use `FUNNEL_DDNS` at the edge instead:

| Variable | Value |
|---|---|
| `FUNNEL_INGRESS_HOSTNAME` | The address of the edge (an A or AAAA record) or its name (a CNAME record) |
| `FUNNEL_DNS_PROVIDER` | `route53` or `cloudflare` |
| `FUNNEL_DNS_ZONE` | The ID of the zone of `FUNNEL_DOMAIN` |
| `FUNNEL_DNS_CLOUDFLARE_TOKEN` | Cloudflare only: a token that can edit DNS in that zone |

On AWS, set `route53_zone_id` in the Terraform module. The instance role then gets the necessary rights. The funnel
page in the console shows the status of the record. Without `FUNNEL_DNS_PROVIDER` or `FUNNEL_DNS_CHECK`, the page
shows the record to add manually. On Fly.io, keep the manual checklist, because Fly gets the certificates with
`fly certs`.

### DNS-01 wildcard certificates

To use DNS-01 wildcards, set these values in `.env` for the DNS provider of `FUNNEL_DOMAIN`:

| DNS provider | `EDGE_DNS_PLUGINS` | `FUNNEL_DNS` | Credentials in `edge.env` |
|---|---|---|---|
| Route 53 | `github.com/caddy-dns/route53@v1.6.0` | `route53` | none on the AWS host (the instance role); else `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` |
| Cloudflare | `github.com/caddy-dns/cloudflare@v0.2.4` | `cloudflare` | `CLOUDFLARE_API_TOKEN` (`Zone.Zone:Read` and `Zone.DNS:Edit` on the one zone) |
| Google Cloud DNS | `github.com/caddy-dns/googleclouddns@v1.1.0` | `googleclouddns` | `GCP_PROJECT`; on a GCE VM nothing else (its service account); else `GOOGLE_APPLICATION_CREDENTIALS` and a key file in `caddy/secrets/` |
| Your own DNS server (BIND, PowerDNS, Knot) | `github.com/caddy-dns/rfc2136@v1.0.0` | `rfc2136` | `RFC2136_KEY_NAME`, `RFC2136_KEY_ALG`, `RFC2136_KEY`, `RFC2136_SERVER` |

Then run `docker compose build edge`. Each value of `FUNNEL_DNS` is a file in `caddy/dns/`. The `reality-ingress` role
uses the same provider files for its bridges. For another provider,
add its plugin to `EDGE_DNS_PLUGINS` and copy one of those files. The Caddy documentation lists the plugins. With
DNS-01, put one line for each namespace, `*.<namespace>.{$FUNNEL_DOMAIN}`, into the funnel block of `caddy/Caddyfile`.

**WARNING:** Give the credentials the right to change the one zone of `FUNNEL_DOMAIN` only. A key that can change
other zones can also take the certificates of other names.

On AWS, the module gives the instance role change rights on the one zone in `route53_zone_id`.

**NOTE:** The edge does not serve the tailnet-only names of serve (#117). Those names are not on the public internet,
so Let's Encrypt cannot check them. node-control signs their certificates with the serve CA.

The edge sends `X-Forwarded-For`. `compose.yaml` thus sets `FUNNEL_CLIENT_IP_HEADER` to `X-Forwarded-For`. It sets
`FUNNEL_TRUSTED_PROXIES` to the compose network, so only the edge can set the client address.

## Tailnet DNS (optional)

node-control can keep DNS records for the tailnet (#286). It writes the records into a file that headscale reads.
headscale then sends the records to all tailnet devices, and it needs no restart. See "Tailnet DNS module" in the
node-control README for the records API, and `docs/dns.md` for all DNS in headlamp.

`compose.yaml` mounts the directory `${DATA_DIR}/dns` into headscale (read only) and into node-control. The mount
alone changes nothing.

**CAUTION:** headscale does not start when `dns.extra_records_path` names a file that does not exist. Do step 1
before step 2.

1. Create the file with an empty list:

   ```sh
   mkdir -p /srv/headlamp/data/dns
   printf '[]\n' > /srv/headlamp/data/dns/extra-records.json
   ```

2. In `config/headscale.yaml`, set `dns.extra_records_path: /dns/extra-records.json`.
3. In `node-control.env`, set `TAILNET_DNS_DB=/var/lib/tailscale/dns.db` and
   `TAILNET_DNS_EXTRA_RECORDS_FILE=/dns/extra-records.json`.
4. Grant `dns.admin` to an operator in the admin policy.
5. Restart headscale and node-control:

   ```sh
   docker compose up -d headscale node-control
   ```

6. Make sure that `GET http://node-control/dns/state` shows `extra_records_file` and no `extra_records_file_error`.

Use the directory of `DATA_DIR` if it is not `/srv/headlamp/data`.

**CAUTION:** node-control writes the full file. It removes all other records from it. Put static records in
`dns.extra_records` of `config/headscale.yaml`.

## Enrolment (optional)

Set `ENROLL_DOMAIN` in `.env` to serve the public enrolment links (`/e/<token>`, `/sub/<secret>`) and the
self-enrolment pages (`/me`, `/i/<token>`, `/oidc/*`) from this host.
The edge reaches node-control on the compose network: `compose.yaml` sets `ENROLL_PUBLIC_LISTEN=:8081`, so the
public pages listen there as well as on the tailnet. Without it the edge gets `connection refused`.

The edge sends only the public paths to node-control. Any other path gets 404. The paths are in
`caddy/enroll-paths.caddy`, which the Caddyfile imports (#260). The bridge front of `reality-ingress` uses the same
file. Do not copy the list into your Caddyfile: when a release adds a path, take the new `caddy/enroll-paths.caddy`. Set `ENROLL_DB`, `ENROLL_CONFIG` and
`ENROLL_SECRET_KEY` in `node-control.env` (see the node-control README, "Enrolment").

While `ENROLL_DOMAIN` is not set, the site has the reserved name `enroll.invalid` and a local certificate. So Caddy asks
no ACME CA for it (#216). The same is true for `funnel.invalid` while `FUNNEL_DOMAIN` is not set.

## Path check test file (optional)

The path check of a bridge (see the ingress-agent README, "Path check") can measure the transfer rate from the
control host. For this, the edge can serve one file of random data at
`https://<HEADSCALE_DOMAIN>/<PATHCHECK_BLOB_PATH>/probe.bin` (#423).

While `PATHCHECK_BLOB_PATH` is not set, the edge has no route for the file. headscale gets the path and sends 404.

1. Make a path that is difficult to guess. Use only letters and digits:

   ```sh
   head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n'
   ```

2. Create the file in the data directory. Make it 1 MiB (`1048576` bytes) or larger. It must not be smaller than
   `ingress_pathcheck_blob_bytes` of the bridges:

   ```sh
   mkdir -p /srv/headlamp/data/pathcheck
   head -c 1048576 /dev/urandom > /srv/headlamp/data/pathcheck/probe.bin
   ```

3. In `.env`, set `PATHCHECK_BLOB_PATH` to the path of step 1. Do not put a `/` in the value.
4. Start the edge again:

   ```sh
   docker compose up -d edge
   ```

5. Make sure that the edge sends 1 MiB:

   ```sh
   curl -s -o /dev/null -w '%{size_download}\n' -r 0-1048575 https://<HEADSCALE_DOMAIN>/<PATHCHECK_BLOB_PATH>/probe.bin
   ```

   The output is `1048576`.
6. On each bridge, set `ingress_pathcheck_blob_url` to the URL of step 5, and run the `ingress-agent` role again.
   Without the role, set `INGRESS_PATHCHECK_BLOB_URL`.

Use the directory of `DATA_DIR` if it is not `/srv/headlamp/data`. The file is the same for all bridges. To stop, remove
`PATHCHECK_BLOB_PATH` from `.env` and do step 4 again.

**CAUTION:** Each transfer sends `ingress_pathcheck_blob_bytes` from this host. The daily budget of each bridge
(`ingress_pathcheck_daily_bytes`) limits this. Keep the budget low if the uplink of this host is metered.


## AWS

[`terraform/modules/control-host/aws`](../../../terraform/modules/control-host/aws/) makes these parts:

- one EC2 instance (Ubuntu 26.04 LTS Minimal, `t3.small` by default) with Docker and the compose plugin;
- an encrypted EBS data volume, mounted at `/srv/headlamp/data`, with daily snapshots;
- a network load balancer that passes 443/tcp, 80/tcp and 3478/udp to the instance, and keeps the client address;
- a security group with these three ports only, and no SSH unless you set `admin_cidrs`;
- an instance role for SSM Session Manager and, as an option, for DNS-01 on one Route 53 zone.

Example root module, in your private repo:

```hcl
module "control" {
  source          = "github.com/valentinalexeev/headlamp//terraform/modules/control-host/aws?ref=<version>"
  name            = "headlamp-control"
  route53_zone_id = "<zone id, only for funnel wildcards>"
}

output "control_address" { value = module.control.public_address }
```

1. Run `terraform apply`.
2. Point your DNS names at the `public_address` output: a CNAME, or a Route 53 alias with `load_balancer_zone_id`.
3. Open a shell on the host with `aws ssm start-session --target <instance_id>`.
4. Copy your directory to `/srv/headlamp/compose` on the host, then do "First start".

Set `load_balancer = false` to use an Elastic IP on the instance and no load balancer. The ports stay the same.

**CAUTION:** The module sets `prevent_destroy` on the data volume. The volume holds the tailnet. To remove it, first
remove the block from the module code or the volume from the state.

## GCP

[`terraform/modules/control-host/gcp`](../../../terraform/modules/control-host/gcp/) makes these parts:

- one GCE VM (Ubuntu 26.04 LTS Minimal, `e2-small` by default) with Docker and the compose plugin, and OS Login;
- a persistent data disk, mounted at `/srv/headlamp/data`, with daily snapshots;
- a static external address on the VM, or with `load_balancer = true` on a passthrough network load balancer;
- a firewall rule for 443/tcp, 80/tcp and 3478/udp only, and no SSH unless you set `admin_cidrs`;
- a service account with no project role. As options, it can change one Cloud DNS zone and read listed secrets.

Example root module, in your private repo:

```hcl
module "control" {
  source   = "github.com/valentinalexeev/headlamp//terraform/modules/control-host/gcp?ref=<version>"
  name     = "headlamp-control"
  project  = "<project>"
  region   = "europe-west3"
  zone     = "europe-west3-a"
  dns_zone = "<managed zone name, only for funnel wildcards>"
}

output "control_address" { value = module.control.public_address }
```

1. Run `terraform apply`.
2. Point your DNS names at the `public_address` output (A records).
3. Open a shell on the VM with `gcloud compute ssh <instance_name> --tunnel-through-iap` (see the module README).
4. Copy your directory to `/srv/headlamp/compose` on the VM, then do "First start".

See [`docs/gcp.md`](../../../docs/gcp.md) for the funnel record, Secret Manager and Memorystore on GCP.

**CAUTION:** The module sets `prevent_destroy` on the data disk. The disk holds the tailnet. To remove it, first
remove the block from the module code or the disk from the state.

## Operations

### Backups

The data directory holds all the state: the headscale database, the node keys and the data of the apps. On AWS, the
module takes a snapshot of the volume each day and keeps it for 14 days (`snapshot_retain_days`).

To restore on AWS:

1. Stop the apps with `docker compose down`.
2. Remove the old volume from the state: `terraform state rm 'module.control.aws_ebs_volume.data'`.
3. Set `data_snapshot_id` in the module to the snapshot id, and run `terraform apply`.

The old volume stays in the account. Delete it yourself after you make sure that the restore worked.

The daily snapshot can lose up to one day of changes. For continuous backup to S3-compatible storage, a restore on a new host and a recovery drill, see the sample in [`backup/`](backup/README.md).

### Upgrades

1. Read the release notes of the new version.
2. Change the image digests in `.env`.
3. Run `docker compose pull`, then `docker compose up -d`.

If the new version does not work, put the old digests back and run `docker compose up -d`.

**CAUTION:** headscale changes its database on upgrades. Take a snapshot before you upgrade headscale.

### Keys

- The headscale API key of node-control expires. Make a new key, change `node-control.env`, and run
  `docker compose up -d node-control`. Then expire the old key with `headscale apikeys expire`.
- The pre-auth keys are used only at the first start. The nodes keep their identity in the data directory.

### Change the policy

`config/acl.json` is a file in your private repo (`policy.mode: file`). Know these 3 traps (#261):

1. **`docker compose up -d` does not load a changed `acl.json`.** The file is a bind mount, so compose sees no
   change, and headscale keeps the old policy.
2. **A new file can stay invisible to the container.** `git pull`, `sed -i` and most editors write a new file. On
   Linux, the bind mount still shows the old file, also after a restart. Only a new container sees the new file.
3. **A policy that passes CI can stop headscale at its next restart.** CI checks the policy against test users. On
   the live server a login can match 2 users (#253). Then headscale refuses the policy at start. It stays in a
   restart loop. A running headscale does not check again, so the fault waits for the next restart.

To change the policy, run this script from this directory after you change `config/acl.json`:

```sh
scripts/policy-apply.sh               # check, load, confirm
scripts/policy-apply.sh --check-only  # only the check (for example in a deploy script, before a restart)
```

1. It checks the file with `headscale policy check` in the running headscale, against the live users and nodes.
   It leaves out the `tests` block, because the test sources need the tagged nodes of CI. On a failed check, it
   stops, and headscale keeps the old policy.
2. If the container sees an old file, it makes a new container (`up -d --force-recreate headscale`).
3. Else it loads the policy with `SIGHUP`, with no restart. It confirms the load in the headscale log.
4. headscale 0.29 refuses a `SIGHUP` load when only a `tests` entry fails, for example a tag with no node yet. In
   that case the script restarts headscale, which loads the policy with a warning.

Run `scripts/policy-apply.sh --check-only` before each restart of headscale, also for an upgrade. Then a restart
cannot start a policy that the live users refuse.

**Database mode.** With `policy.mode: database`, the policy is in the headscale database. Change it in the policy
console of node-control. The console checks the policy against the live state, and reverts it if you do not confirm
it.

Use database mode when more than one person changes the policy, or when you change it often. Use file mode when
you want each policy change in git, with a review. To move to database mode, set `policy.mode: database` and remove
`policy.path` in `config/headscale.yaml`. Then put the policy in with `headscale policy set -f <file>` in the
container, and restart headscale.

## Test

`make test-funnel-tls-e2e` runs the edge with a test ACME server (Pebble) and funnel-ingress. It checks that a
published host gets a certificate at its first request, and that other hosts get none.

`make test-compose-control` runs this directory on the local Docker with the images built from this tree. It uses
the internal CA of Caddy in place of Let's Encrypt. A client then joins the tailnet through the edge and reaches
node-control.
