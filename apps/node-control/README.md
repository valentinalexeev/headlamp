# node-control (Go)

node-control is a small web UI and JSON API. Use it to start, stop and inspect your exit nodes. It also gives optional user enrolment for a REALITY bridge proxy.

node-control is a single static Go binary that embeds a tailscale node (`tsnet`). The binary joins your headscale tailnet and listens **only on its tailnet address**:

- `:80` is the admin listener.
- `:8081` is the public enrolment listener, when `ENROLL_DB` or `ENROLL_REDIS=1` is set.

node-control exposes nothing outside the tailnet. Publish no port for it on your platform (on Fly.io, `fly.toml` has no
`[[services]]`).

A bridge is an entry host (xray/Reality front plus bridge agent) for clients on restrictive networks. For compatibility, these items keep the historical name `ingress`:

- The code.
- The `ingresses` JSON key.
- The `tag:ingress` headscale tag.
- The `AGENT_*` variables.
- The `/enroll/ingresses` endpoint paths.
- The Ansible role and service names.

node-control replaces the earlier Python implementation. It has the same HTTP API and the same enrolment database format.

node-control starts and stops exit nodes on these clouds: Yandex Compute, OCI Compute, OpenStack, AWS EC2 and Fly
Machines. OpenStack includes Selectel and other OpenStack clouds. node-control itself runs on any container host that
can reach headscale. Use the compose files in `examples/compose/control/` on AWS or any Docker host, or the
`fly.toml` here on Fly.io.

## Environment

Put secrets in the secret store of your platform (on Fly.io, Fly secrets). Put plain settings in the environment (on
Fly.io, `fly.toml`).

At start, node-control logs one `credential fingerprint` line for each secret variable that is set (#302). The line
gives the name, the length and the first 8 hex digits of the SHA-256. It holds no part of the value. Compare it with
the same fingerprint of the value in your secret store, to see whether the value arrived unchanged. With Docker
Compose, write secret values in single quotes in an `env_file` (see `examples/compose/control/README.md`). Compose
expands `$` in a value without quotes.

### Secrets from Google Secret Manager

A secret variable can hold a reference instead of the value (#361). `gcpsm://projects/<project>/secrets/<secret>`
reads the latest version. `.../secrets/<secret>/versions/<n>` reads version `n`. node-control reads each reference
once at start, with Application Default Credentials (`GOOGLE_APPLICATION_CREDENTIALS`, or the VM's service account on
GCE). When a read fails, node-control does not start. The
service account needs `roles/secretmanager.secretAccessor` on each secret. A trailing newline of the value is removed.

- It applies to the secret variables of the fingerprint list (`HEADSCALE_API_KEY`, `TAILSCALE_AUTH_KEY`,
  `ENROLL_SECRET_KEY`, `OIDC_CLIENT_SECRET`, `NODE_CONTROL_STATE_KEY`, `TASKS_RUNNER_TOKEN`, the OpenStack
  `<NAME>_PASSWORD` and the others) and to `REDIS_URL`. Not to `AWS_SECRET_ACCESS_KEY`: the AWS SDK reads it from the
  process environment, so node-control refuses a reference there.
- The start log has one line with the names it read (`secrets read from Secret Manager`), never a value. The
  fingerprint line is of the value, not of the reference.
- A variable with a plain value does not change. Without a reference, node-control makes no call to Google.

| variable | purpose |
|---|---|
| `HEADSCALE_LOGIN_SERVER` | The headscale URL. It is the control server of the embedded node and the base of the node API. |
| `HEADSCALE_API_KEY` | Secret. It lists nodes for discovery and for the tailnet status. Without it, `/tailnet/status` answers `not_configured` and only explicitly configured nodes exist. |
| `TAILSCALE_AUTH_KEY` | Secret. The pre-auth key for the tailnet identity of this app. The tags come from the key, not from the client. |
| `TAILNET_HOSTNAME` | The name on the tailnet. The default is `node-control`. |
| `TAILNET_INFRA_NODES` | Optional. Node names, comma-separated, that count as infrastructure for the expiry warnings, besides nodes that advertise routes. See "Expiry warnings". |
| `TAILNET_RECOVERY_KEY_TAGS` | Optional. The tags of the recovery keys, comma-separated. The default is `tag:exit,tag:tailguard`. `off` turns the key warning off. See "Expiry warnings". |
| `TSNET_VERBOSE` | `1` forwards the logs of the embedded tailscale node (a large quantity of log lines). By default, the app logs only messages for users, such as the login URL. At start, the app waits up to 60 s for the node to join the tailnet. If the node cannot join (bad auth key, control server not reachable), the app exits with a non-zero code. |
| `REDIS_URL` | Secret (never in a plain config file such as `fly.toml`). The plain `redis://` URL of the shared Redis on a private network. **Percent-encode the password** if it has `/`, `?`, `#` or `@` (#217). A base64 password often has `/`, and then the URL does not parse: `python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$PW"`. Or make the password with `openssl rand -hex 32`, which has none of these. When it is set, the tailscale state is in Redis, not in a file (see "Tailscale state"). When it is not set, the state is in a file under `/var/lib/tailscale`, as before. |
| `REDIS_CA_FILE` | Optional. A PEM file with the CA certificates that a `rediss://` `REDIS_URL` must chain to, instead of the system roots. Memorystore for Redis with in-transit encryption has its own server CA: download it (`gcloud redis instances describe ... --format='value(serverCaCerts[0].cert)'`) and set this. A file that does not read or has no certificate stops the start. |
| `REDIS_KEY` | Optional hash key for the state. The default is `<FLY_APP_NAME or TAILNET_HOSTNAME>:tsnet` (for example `node-control:tsnet`; Fly.io sets `FLY_APP_NAME`). It must have the form `<app>:<name>` and must not contain `* ? [ \`. |
| `NODE_CONTROL_STATE_KEY` | Secret. 32 random bytes, base64 (`openssl rand -base64 32`). It encrypts the Redis state (AES-256-GCM). It is required with `REDIS_URL` unless `STATE_ALLOW_PLAINTEXT=1`. Without `REDIS_URL`, the app ignores it and logs a warning. |
| `STATE_ALLOW_PLAINTEXT` | `1` keeps the Redis state unencrypted. This is an explicit opt-out. We do not recommend it, because the state holds node private keys. |
| `STATE_IMPORT_FROM` | Optional path of a tailscaled or tsnet state file (for example `/var/lib/tailscale/tailscaled.state`). The app imports the file one time at start when the Redis hash is empty. In other conditions, the app ignores it. |
| `NODES_CONFIG` | Optional overrides file. The default is `/srv/app/nodes.json`. If the file does not exist, the app continues. If the file is malformed, the app does not start. |
| `ENROLL_ALLOWED_HOSTS` | Optional for the core. **Required** by the policy module (`POLICY_DB`) and the tasks module (on when `REDIS_URL`, `NODE_CONTROL_STATE_KEY` and `TASKS_RUNNER_TOKEN` are set). Comma-separated Host values that the admin listener accepts. Any other value gets 400. Set it to block DNS rebinding. `*` allows any host (those two modules refuse it). `*.example.com` allows any host that ends in `.example.com` (list `example.com` too for the bare name), as in the Python app. |
| `ENROLL_DB` | The path of the SQLite database. It enables enrolment. Put it on the state volume: `/var/lib/tailscale/enroll.db`. |
| `ENROLL_REDIS` | `1` keeps the enrolment data in Redis, not in SQLite, so no volume is necessary (see "Enrolment in Redis"). It turns on enrolment, like `ENROLL_DB`. It needs `REDIS_URL`, `NODE_CONTROL_STATE_KEY`, `ENROLL_CONFIG` and `ENROLL_SECRET_KEY`. The app then does not use `ENROLL_DB`. |
| `COMPAT_STRICT` | `true` or `false`. The default is `false` (#300). With `true`, node-control refuses a component whose interface version is outside its compatibility matrix. It sends no credentials to such an ingress agent, and answers `409` to such a funnel ingress. Such a task runner gets no task. With `false`, it only warns: on the Fleet page, in Attention and in `fleet-check.sh`. With `true`, a component that reports no interface version (before 0.18.0) is refused too (#322); a component that has not answered yet is not. Turn it on only after every component runs 0.18.0 or newer. See "Compatibility" under "Fleet". |
| `HEALTH_LISTEN` | Optional, `host:port`, for example `:9001` (#196). Serves only `GET /healthz` on this plain TCP address: `200 {"status":"ok"}` while the embedded tailscale node is `Running`, else `503` with the state. For a platform health check, such as the `[checks]` section of `fly.toml`. The admin app stays on the tailnet only. |
| `ENROLL_PUBLIC_LISTEN` | Optional, `host:port`, for example `:8081`. With enrolment on, the public enrolment pages (`/e/`, `/sub/`, `/me`, `/oidc/*`) are also served on this plain TCP address, not only on the tailnet port 8081. Use it when a TLS edge on the same host (for example the Caddy of `examples/compose/control`) serves `link_host`, so people can enrol before they have any tunnel. The admin app stays on the tailnet only. Do not publish this port on the host: only the edge may reach it. |
| `ENROLL_REDIS_KEY` | The key prefix of the enrolment data, `<app>:<name>`. The default is `<app>:enroll`. |
| `ENROLL_IMPORT_FROM` | With `ENROLL_REDIS=1`: the path of an old enrolment SQLite file. The app copies it into Redis one time, when Redis holds no enrolment data. The app opens the file read-only and does not change it. |
| `ENROLL_CONFIG` | The description of the enrolment bridges, for example `/srv/app/enroll.json`. It is required with `ENROLL_DB` or `ENROLL_REDIS=1`. "Enrolment" gives the shape. |
| `ENROLL_SECRET_KEY` | Secret, at least 16 bytes. It derives subscription secrets. It is required with `ENROLL_DB` or `ENROLL_REDIS=1`. |
| `AGENT_URL`, `AGENT_TOKEN` | The address (dialled through the tailnet) and bearer token of the agent of the first bridge. They are required with `ENROLL_DB` or `ENROLL_REDIS=1` only for the old single-host `enroll.json`. In the list shape, they are the optional fallback of the FIRST entry (no `agent_url`, no `AGENT_TOKEN_<NAME>`). |
| `HY2_OBFS_<NAME>` | The Salamander password of a bridge with `hy2_port`, the same as its `hy2_obfs_password`. Same name rule as `AGENT_TOKEN_<NAME>`. Without it, the profile has no obfuscation, and a bridge with Salamander does not answer. |
| `ENROLL_TAILNET_DST` | The ACL destinations that clients of a bridge with `"tailnet_access": "all"` may reach, comma-separated, for example `tag:lan:*,tag:db:5432`. Empty by default. See "Tailnet access through a bridge". |
| `ENROLL_SELECTION_UI` | `1` turns on the bridge selection console (#314). Off by default. See "Bridge selection console". |
| `XHTTP_ENC_<NAME>` | The client half of the VLESS Encryption pair of a bridge with `xhttp` (#520). Same name rule as `AGENT_TOKEN_<NAME>`. Without a valid value, the profiles leave XHTTP out, because the bridge refuses VLESS without encryption. |
| `ENROLL_INGRESS_TAG` | The ACL source of the generated tailnet access rule. The default is `tag:ingress`. Set it to the tag of the bridge's SOCKS tailscaled, which comes from `socks_authkey`. |
| `AGENT_TOKEN_<NAME>` | One bearer token for each bridge. `<NAME>` is the bridge name in upper case, with `-` as `_` (`ingress-2` reads `AGENT_TOKEN_INGRESS_2`). The `token_env` of an entry names another variable in its place. |
| `POLICY_DB` | The path of the SQLite change history. It enables the policy console (`/policy`). Put it on the state volume: `/var/lib/tailscale/policy.db`. It needs `HEADSCALE_LOGIN_SERVER` and `HEADSCALE_API_KEY`. |
| `POLICY_ADMIN_USERS` | Comma-separated tailnet logins that can use the console (required with `POLICY_DB`). Tagged nodes never have access. |
| `POLICY_REVERT_SECONDS` | The time in seconds to confirm a change before the automatic revert. From 30 to 900. The default is 120. |
| `POLICY_MAX_BYTES` | The largest policy that the console accepts. From 1024 to 4194304. The default is 262144. |
| `TASKS_*` | The scheduled-task module. It is on when `REDIS_URL`, `NODE_CONTROL_STATE_KEY` and `TASKS_RUNNER_TOKEN` are set. "Tasks module" gives the variables and defaults. |
| `YANDEX_SA_KEY_JSON`, `YANDEX_FOLDER_ID` | The Yandex service account key, and the folder for the lookup by name. The account needs `compute.operator` and `compute.viewer`. |
| `YANDEX_API_ENDPOINT`, `YANDEX_IAM_ENDPOINT` | Optional. The compute API and IAM API of a separate cloud installation, for all Yandex nodes, for example `https://compute.api.<domain>` and `https://iam.api.<domain>`. Both must be https URLs. If they are not set, the app uses the public endpoints. |
| `OCI_USER_OCID`, `OCI_TENANCY_OCID`, `OCI_FINGERPRINT`, `OCI_PRIVATE_KEY`, `OCI_REGION`, `OCI_COMPARTMENT_ID` | The OCI credentials, and the default region and compartment. |
| `SELECTEL_ACCOUNT_ID`, `SELECTEL_PROJECT_ID`, `SELECTEL_USER`, `SELECTEL_PASSWORD`, `SELECTEL_REGION`, `SELECTEL_AUTH_URL` | The service user, the default region and the optional auth URL of the default OpenStack cloud (Selectel). |
| `OPENSTACK_CLOUDS` | Optional. Other OpenStack-compatible clouds, as `NAME=https://<keystone>/v3`, comma separated. `NAME` is upper case. The credentials of each cloud are `NAME_ACCOUNT_ID`, `NAME_PROJECT_ID`, `NAME_USER`, `NAME_PASSWORD` and `NAME_REGION`. Only this variable sets where these credentials go, so `nodes.json` cannot send them to a different URL. |
| `AWS_REGION` | The region of the `aws` nodes that do not set `"aws": {"region": ...}`. **Required off EC2.** On an EC2 host, the host's own region from IMDSv2 is the default (#220). Then node-control in a container on a bridge network needs the IMDS hop limit 2 (`control-host/aws` `metadata_hop_limit`). |
| `AWS_PROFILE`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_ENDPOINT_URL_EC2`, `AWS_ENDPOINT_URL_AUTO_SCALING` | The standard AWS credential chain. Use an instance or task role if possible, so that no key is necessary. The endpoint override is optional. See "AWS permissions". |
| `GCP_PROJECT` | The project of the `gcp` nodes that do not set `"gcp": {"project": ...}`. **Required off GCE.** On a GCE host, the host's own project from the metadata server is the default (#221). |
| `GCP_ZONES` | Optional. Comma-separated zones in which the `gcp` provider looks for a VM. Empty (default): all zones, in one aggregated list call. |
| `GOOGLE_APPLICATION_CREDENTIALS` | Optional. The `gcp` provider uses Application Default Credentials: this file (a service account key or a Workload Identity Federation config), or the metadata server on GCE. See "GCP permissions". |
| `FLY_API_TOKEN` | The app-scoped deploy token for the controlled Fly app or apps. |
| `ADMIN_CONFIG` | Optional. The path of the admin roles file (see "Admin roles"). A file that does not parse, has an unknown field or names an unknown role stops the start. |
| `ADMIN_USERS` | Optional. Comma-separated tailnet logins that get the `owner` role. |
| `ADMIN_DB` | Optional. The path of the SQLite file for the roles and grants that you change in the UI (see "Change roles in the UI"). If it is not set and `REDIS_URL` is set, Redis keeps them. If neither is set, the Access page is off. |
| `ADMIN_REDIS_KEY` | Optional. The Redis key prefix for the roles and grants. The default is `<app>:admin`, with the app named as for the tailnet state. |

## Admin roles

The tailnet ACL decides who can reach port 80 at all. Admin roles decide what each user can do there. Every admin
route needs one permission. The server refuses to start if a route has none.

A permission is a feature and a level. A higher level includes the lower ones:

- `view`: read the page and its data.
- `operate`: do the daily actions.
- `admin`: change the configuration.

| Feature | `view` | `operate` | `admin` |
|---|---|---|---|
| `overview` | the overview, tailnet status | | |
| `nodes` | node list and status | start, stop | |
| `enroll` | devices, bridges, people, invitations | create, revoke, extend, links, rotate, withdraw invitations | approve bridges, lock people, make invitations |
| `tasks` | tasks, runs, sessions, config | run now, cancel, start or stop a session | edit config and secrets |
| `policy` | the policy, preview | | apply, confirm, revert |
| `funnel` | state, config, audit | | namespaces, keys, routes, blocks |
| `audit` | the activity page, the change log of roles and grants | | |
| `admin` | the Access page: roles, grants, export | | change roles and grants, import |

The built-in roles:

| Role | Permissions |
|---|---|
| `viewer` | `view` on every feature |
| `operator` | `viewer`, plus `operate` on `nodes`, `tasks` and `enroll` |
| `owner` | `admin` on every feature, `admin` included |

A user who holds no permission sees no page and gets `403` everywhere. A tagged node is never a user. The menu shows
only the pages a user can open. Buttons for actions a user cannot do still show, but the server refuses the request.

### Who gets which role

Three sources add up:

1. `ADMIN_USERS`: each login is an `owner`.
2. `ADMIN_CONFIG`: a JSON file with custom roles and grants. Mount it like `NODES_CONFIG`. The UI cannot change it.
3. The roles and grants that you change on the Access page (see "Change roles in the UI").
4. The old lists `POLICY_ADMIN_USERS`, `FUNNEL_ADMIN_USERS` and `TASKS_ADMIN_USERS`: each login is `admin` of that
   one feature. They keep working.

An example file is in
[`examples/private-repo/fly/node-control/admin.example.json`](../../examples/private-repo/fly/node-control/admin.example.json):

```json
{
  "roles": {
    "netops": ["*.view", "nodes.operate", "funnel.admin"]
  },
  "grants": [
    {"subject": "alice@", "roles": ["owner"]},
    {"subject": "bob@example.com", "roles": ["netops"]},
    {"subject": "carol@", "roles": ["viewer"]}
  ]
}
```

- A custom role is a list of `feature.level`. `*.level` means every feature, but not `admin`. To give `admin`, write
  `admin.view` or `admin.admin`.
- A built-in role name cannot be redefined.
- A `subject` is a tailnet login, written as in the old lists. The group subject `group:<name>` is reserved for OIDC
  (#102).

### Change roles in the UI

The Access page (`/admin`) shows all roles and grants. A user with `admin.admin` can change them there. The page is
on when `ADMIN_DB` or `REDIS_URL` is set.

The page shows two types of grant:

- **file**: a grant from `ADMIN_USERS`, `ADMIN_CONFIG` or an old list. The page cannot change or remove it. Use these
  grants as break-glass owners: if all grants on the page are removed, these users still have their roles.
- **store**: a grant that is set on the page. node-control keeps it in `ADMIN_DB` or in Redis.

The server checks these rules for each change:

- You cannot change your own grants.
- You can grant or remove a role only if you hold all its permissions.
- You can create, change or delete a role only if you hold all its permissions, before and after the change.
- You cannot change a built-in role or a role from `ADMIN_CONFIG`.
- You cannot delete a role while a grant uses it.

A change applies at once. Other instances that use the same Redis apply it in 1 second. You do not restart
node-control. Each change goes into the change log, with the time and the user. The log keeps the 1000 newest
entries. A user with `audit.view` sees it on the Access page and on the Activity page.

To move the grants from the file to the UI:

1. Open the Access page as an owner.
2. Click **Import** and select your `ADMIN_CONFIG` file.
3. Make sure that the grants show as **store**.
4. Remove the grants from the file, but keep one owner as the break-glass owner.
5. Restart node-control.

CAUTION: Import replaces all stored roles and grants. The rules above also apply to the imported content.

**Export** gives the stored roles and grants in the `ADMIN_CONFIG` format.

NOTE: A `group:<name>` grant applies only to an admin who signed in with OIDC on the console (see the next section).
Without the sign-in, only tailnet logins match.

### Sign in with OIDC on the console

With `ADMIN_OIDC=1` (#366), an admin can sign in to the console with your identity provider. A `group:<name>` grant
then applies to them while the session lasts. The tailnet check does not change:

- The console stays on the tailnet only. Every admin route still asks the tailnet who calls, and refuses a tagged node.
- The sign-in adds the groups of the ID token to the caller's tailnet login. It adds nothing else.
- The person who signs in must be the tailnet login. The verified email of the ID token must be the login. For a
  login without a domain (`alice@`), the name before the `@` must match. Another account gets `403` and no groups.
- The session cookie is valid only for the tailnet login that signed in. On another device with another login, it
  gives nothing.

The sign-in needs HTTPS, so node-control serves the console also at `https://<ADMIN_CONSOLE_NAME>` on its tailnet
address, port 443. It uses the serve certificate, so the serve module must be on (`SERVE_DB`, `SERVE_ZONE`). With
`SERVE_CERT_SOURCE=acme`, browsers trust the certificate. With the serve CA, install the CA on the admin devices
(`/serve/ca.crt`). The name resolves to node-control through the serve DNS answers. Plain `:80` stays as before.

The console on port 443 accepts only the Host `ADMIN_CONSOLE_NAME`. Do not add this name to `ENROLL_ALLOWED_HOSTS`:
that list applies only to the plain admin listener on port 80. Each other Host gets `400`. At startup, node-control
logs the host names of each listener (`listener hosts`).

| Variable | Purpose |
|---|---|
| `ADMIN_OIDC` | `1` turns on the sign-in and the console on HTTPS. Unset: no change. |
| `ADMIN_CONSOLE_NAME` | The console name, one label under `SERVE_ZONE`. The default is `console.<SERVE_ZONE>`. A serve service cannot use it. |
| `ADMIN_OIDC_CLIENT_ID` | Required. A client of its own at the identity provider. Register the redirect URL `https://<ADMIN_CONSOLE_NAME>/auth/callback`. |
| `ADMIN_OIDC_CLIENT_SECRET` | The client secret. Empty for a public client (PKCE is used either way). |
| `ADMIN_OIDC_ISSUER` | The issuer. The default is `OIDC_ISSUER`. |
| `ADMIN_OIDC_GROUPS_CLAIM` | The claim with the groups. The default is `OIDC_GROUPS_CLAIM`, then `groups`. |
| `ADMIN_OIDC_SCOPES` | The scopes. The default is `openid email profile groups`. |
| `ADMIN_OIDC_SESSION_HOURS` | The session length, 1 to 24. The default is 8. There is no refresh: sign in again after it. |
| `ADMIN_OIDC_REQUIRED` | `1` (the default): the console on HTTPS needs the sign-in. `0`: the sign-in only adds groups, as before 0.22.0. See "Required sign-in". |
| `ADMIN_OIDC_IDLE_MINUTES` | With the required sign-in: a session ends after this many minutes without a request, 5 to 480. The default is 30. |
| `ADMIN_OIDC_TRUSTED_EMAIL_DOMAINS` | Optional. A comma list of email domains, for example `example.com,corp.example.com`. Unset: off. See "Trusted email domains". |
| `ADMIN_OIDC_REAUTH` | `1`: a sensitive route asks for a new sign-in. It needs `ADMIN_OIDC_REQUIRED=1`. `0` or unset (the default): off. See "Re-authentication for sensitive operations". |
| `ADMIN_OIDC_REAUTH_MINUTES` | With `ADMIN_OIDC_REAUTH=1`: the maximum age of the sign-in for a sensitive route, 1 to 60 minutes. The default is 3. |
| `ADMIN_OIDC_REAUTH_UNPROVEN` | With `ADMIN_OIDC_REAUTH=1`: what node-control does when the identity provider does not prove the new sign-in. `logout` (the default): refuse the sign-in and end the session. `warn`: accept the sign-in and write a warning in the log. |
| `ADMIN_OIDC_REAUTH_ROUTES` | Optional. A comma list of route patterns that changes the sensitive routes. A pattern adds a route. A pattern with `-` before it removes a route. Example: `POST /nodes/{id}/start,-POST /policy/apply`. |

To sign in, open `https://<ADMIN_CONSOLE_NAME>/auth/login`. `GET /auth/me` shows whether you are signed in, and until
when. `POST /auth/logout` signs you out at once.

A grant change on the Access page applies at the next request. A person whom the identity provider removes from a
group keeps the group until the session ends, at most `ADMIN_OIDC_SESSION_HOURS`. Sessions are in memory: a restart
of node-control signs everyone out.

#### Trusted email domains

The sign-in needs `email_verified=true` in the ID token. Some identity providers send `false` or no claim. The best
fix is a mapping at the identity provider:

- Authentik: add a scope mapping to the console client that returns `email_verified: True`. For example
  `return {"email": request.user.email, "email_verified": True}`.
- Keycloak: in the user, turn on "Email verified". Or, for users from an identity provider or LDAP, turn on "Trust
  Email" in that provider. The default `email` client scope then sends `email_verified=true`.
- Microsoft Entra ID: the ID token has no `email_verified`. Add the optional claim `email` to the app registration.
  Then use `ADMIN_OIDC_TRUSTED_EMAIL_DOMAINS` for your verified tenant domains.

If you cannot change the identity provider, set `ADMIN_OIDC_TRUSTED_EMAIL_DOMAINS`. An email in one of these domains
then counts as verified when `email_verified` is false or missing. The rules:

- The domain is the part after the last `@`. The match is exact and does not use case. A subdomain does not match:
  list it on its own.
- The email must still be the tailnet login. A different email is refused with `other_account`, also when it is
  verified.
- At start, node-control logs `admin sign-in trusts email domain without email_verified` once for each domain.

**Warning:** trust a domain only when nobody can sign in at the identity provider with an address there without
owning the mailbox. For example, users must not be able to type their own email at registration, and no external
source may bring in addresses of that domain. Otherwise a person can take the tailnet login of an admin.

#### Sign-in refused

A refused sign-in gets `403` and a page that tells the cause. The log line `admin sign-in refused` has the same cause
in the field `reason`.

| `reason` | Cause | What to do |
|---|---|---|
| `no_email` | The ID token has no email address. | Add the `email` scope or claim to the console client at the identity provider. |
| `email_not_verified` | The claim `email_verified` is false or missing. | Make the identity provider send `email_verified=true` for the console client. Some providers send `false` by default, for example Authentik with an external source. If you cannot, and the domain is safe, add it to `ADMIN_OIDC_TRUSTED_EMAIL_DOMAINS` (see "Trusted email domains"). |
| `other_account` | The verified email is not the tailnet login. | Sign out of the identity provider and sign in with the account of your tailnet login. The log line shows the other email in the field `email`. The page does not show it. |

#### Required sign-in

`ADMIN_OIDC_REQUIRED=1` is the default with `ADMIN_OIDC=1` (#448). Then the console on HTTPS needs two factors on
each request. The first is the tailnet login of a person, not a tagged node. The second is a session of the same login.

- Each route on port 443 needs both, except `/auth/*` (the sign-in) and `/healthz`.
- A page load without a session goes to `/auth/login?next=<page>`. After the sign-in, the browser opens the page
  again. `next` accepts only a path on the console. Other values open `/`.
- An API call without a session gets `401` with a JSON body. A session of another tailnet login gets `403`.
- A session ends at its expiry (`ADMIN_OIDC_SESSION_HOURS`) or after `ADMIN_OIDC_IDLE_MINUTES` without a request.
  Each request with the session cookie resets the idle timer. Then the next page load goes to the sign-in again.
- Without a session, the login has no role on port 443. This includes the logins of `ADMIN_USERS`.
- The top bar shows "Sign in", or "Signed in as <login> (expires <time>)" and "Sign out".

With `ADMIN_OIDC_REQUIRED=0`, the console works as before 0.22.0: the tailnet login alone gets its roles, and the
sign-in only adds the groups. There is no idle timeout.

#### Re-authentication for sensitive operations

With `ADMIN_OIDC_REAUTH=1` (#469), a sensitive route on port 443 needs a recent sign-in, not only a session. Recent
means not older than `ADMIN_OIDC_REAUTH_MINUTES` (default 3). The time of the sign-in is the claim `auth_time` of the
ID token.

These routes are sensitive by default:

| Area | Routes |
|---|---|
| Keys | `POST /enroll/devices/{id}/rotate-secret`, `GET` and `POST /funnel/namespaces/{name}/keys`, `POST /serve/services/{id}/keys` |
| Grants and roles | `POST /admin/grants`, `PUT` and `DELETE /admin/roles/{name}`, `POST /admin/import`, `POST /enroll/tailnet-grants/*` (mode, targets, subject, convert), `DELETE /enroll/tailnet-grants/targets/{name}`, `POST /enroll/ingresses/{name}/approve`, `POST /enroll/invites` |
| Policy | `POST /policy/apply`, `POST /policy/revert/{id}`, `POST /enroll/tailnet-acl`, `POST /enroll/selection/apply` |
| Secrets | `GET` and `PUT /tasks/secrets` |

`POST /policy/confirm` and `POST /policy/revert-now` are not sensitive. Thus a policy change can always be confirmed
or reverted. To change the list, use `ADMIN_OIDC_REAUTH_ROUTES`. node-control does not start if a pattern in that
setting is not an admin route. It also does not start if the route has no permission check.

When the sign-in is too old:

- A page load goes to `/auth/login?reauth=1&next=<page>`.
- An API call gets `401` with a JSON body. The body has `"reauth": true` and the sign-in link in `login`. node-control
  does not do the operation. After the sign-in, do the operation again.
- The log has `admin re-authentication required`.

The new sign-in sends `prompt=login` and `max_age` to the identity provider. A correct identity provider then asks for
the password (or other factor) again, and sends a new `auth_time`. Then node-control replaces the session.

Some identity providers do not obey `max_age`, or do not send `auth_time`. Then the new sign-in is not proven.
`ADMIN_OIDC_REAUTH_UNPROVEN` sets what node-control does:

| Value | Result | Log line (`reason` field) |
|---|---|---|
| `logout` (the default) | The sign-in gets `403`. The session ends and you are signed out. | `admin re-authentication refused` (`no_auth_time` or `auth_time_old`) |
| `warn` | The sign-in is accepted as recent. | `admin re-authentication not proven by the IdP, accepted` (the same reasons) |

**Warning:** with `warn`, a sensitive route does not get a new sign-in from such an identity provider. Use `warn` only
for a short time, until the identity provider sends `auth_time`.

`GET /auth/me` shows `reauth_minutes`, and `fresh_until`: the time when a sensitive route asks for a new sign-in
again. The break-glass listener on port 80 does not ask for re-authentication.

#### Break-glass listener

The plain admin listener on port 80 does not change. It does not ask for the sign-in. The logins of `ADMIN_USERS` and
the other grants by login use it with one factor: the tailnet login. Use it when the identity provider is down.
Restrict it in the tailnet policy to the owners' devices, or block port 80 for the admins and open it only in an
emergency.

#### Threat model of the console sign-in

- A stolen or lost admin device that is still on the tailnet does not open the console on HTTPS. The thief also
  needs the identity provider account. An open browser session ends after `ADMIN_OIDC_IDLE_MINUTES` without use.
- A stolen session cookie does not work on a device with another tailnet login (`403`).
- The session id is 256 random bits. The server keeps only its hash. The cookie is `__Host-`, `Secure`, `HttpOnly`
  and `SameSite=Strict`. Sessions are in memory: a restart ends all of them.
- `next` is not an open redirect: an absolute URL, `//host`, a backslash and control characters open `/`.
- The break-glass listener on port 80 has one factor. Anyone with the tailnet login of an owner and access to port 80
  in the tailnet policy has the console.
- Without `ADMIN_OIDC_REAUTH=1`, sensitive operations do not ask for a new sign-in during the session. With it, a
  person who gets an open browser session still needs the identity provider account for a sensitive operation (see
  "Re-authentication for sensitive operations").

### Admin console on HTTPS: checklist

Do these steps to serve the console at `https://<ADMIN_CONSOLE_NAME>` with the OIDC sign-in. Do them in this sequence.

1. Turn on the serve module (`SERVE_DB`, `SERVE_ZONE`) and get its certificate (`SERVE_CERT_SOURCE`). The console
   uses the serve certificate.
2. Add the serve zone to the split DNS of `headscale.yaml`, with the tailnet address of node-control. The Serve page
   shows the line:

   ```yaml
   dns:
     nameservers:
       split:
         svc.example.com:
           - 100.64.0.1
   ```

3. Add a policy rule for the admins to node-control, port 443 (the console) and port 53 (its DNS server):

   ```json
   {"action": "accept", "src": ["group:admins"], "dst": ["tag:node-control:443", "tag:node-control:53"]}
   ```

   Add policy tests for it. `examples/compose/control/config/acl.json` has the rule and its tests.
4. Make a client at the identity provider for the console:
   - a public client with PKCE, or a confidential client with a secret;
   - the redirect URL `https://<ADMIN_CONSOLE_NAME>/auth/callback` only;
   - the scopes `openid email profile groups`, and the claim with the groups;
   - the claim `email_verified=true` for the email of each admin.
5. Set the variables of node-control: `ADMIN_OIDC=1`, `ADMIN_OIDC_CLIENT_ID`, `ADMIN_OIDC_ISSUER` (or `OIDC_ISSUER`),
   and `ADMIN_OIDC_CLIENT_SECRET` for a confidential client. Set `ADMIN_CONSOLE_NAME` if you do not use the default
   `console.<SERVE_ZONE>`. Do not add the console name to `ENROLL_ALLOWED_HOSTS`.
6. Restart node-control. Make sure that the log has `console on https` and a `listener hosts` line for `admin-tls`.
7. On an admin device, reconnect the Tailscale client. macOS uses a new split DNS route only after a reconnect.
8. Open `https://<ADMIN_CONSOLE_NAME>/auth/login` and sign in. Then open `https://<ADMIN_CONSOLE_NAME>/auth/me`. It
   shows that you are signed in, and until when.

#### Troubleshooting

| Symptom | Cause | What to do |
|---|---|---|
| The console name times out on each device | The policy does not let the admins reach `tag:node-control:53`. The connection opens, and the filter drops the queries. | Add the rule of step 3. |
| The console name does not resolve on macOS only | The client did not get the new split DNS route. | Reconnect the Tailscale client. |
| `400 Invalid host header` | The browser uses a name that is not `ADMIN_CONSOLE_NAME`, or node-control is older than 0.21.2. Before 0.21.2, the console name had to be in `ENROLL_ALLOWED_HOSTS`. | Open the console with `ADMIN_CONSOLE_NAME`. On an older release, add the name to `ENROLL_ALLOWED_HOSTS`. |
| `403` after the sign-in | The sign-in was refused. | See "Sign-in refused". The log line `admin sign-in refused` gives the cause. |

### No admin configured

If no source names anyone, node-control logs a warning at every start. Every user who can reach the console can
then use all of it, as in earlier releases. Set `ADMIN_USERS` to close it. This open mode is removed in 1.0.0.

## Tailscale state

When `REDIS_URL` is set, the embedded node keeps its identity in one Redis hash, not in a file. Each field of the hash is a tailscale state key. The default hash is `node-control:tsnet`. `NODE_CONTROL_STATE_KEY` encrypts the values at rest (AES-256-GCM). The ciphertext is bound to the hash key and field, so a copy in a different location does not decrypt. A start with `REDIS_URL` and no key is an error, unless you set `STATE_ALLOW_PLAINTEXT=1`.

Redis rules (shared instance):

- Use plain `redis://` on the private network and database 0 only.
- The code sends only these commands: `HELLO 2`, `PING`, `HGET`, `HSET`, `HDEL`, `HLEN`, `HEXISTS` and, for `-force` only, `HKEYS` on the small state hash.
- go-redis always opens with `HELLO 2`. `HELLO 2 AUTH <user> <pass>` does the authentication and keeps the connection on RESP2.
- The code never sends `CLIENT`, `SELECT`, `FLUSH*`, `KEYS` or `SCAN`. A test records every command.
- The key has the app name as its prefix (`<app>:`) and has no TTL.
- Nothing polls Redis. The node writes state rarely.
- The connection uses the normal OS dialer, not the tailnet.
- If Redis is not reachable at start, the app stops with a non-zero exit code.
- Error text never contains the URL, the password or the key.

To move a current identity (so the node keeps its tailnet address), do one of these procedures:

- Set `STATE_IMPORT_FROM` to the current state file for the first start. The app imports the file only while the Redis hash is empty, and then ignores the setting.
- Run the import manually in the container (on Fly.io, from `fly ssh console`; with Docker, `docker exec`):

```
node-control state-import -from /var/lib/tailscale/tailscaled.state [-force]
```

The importer reads the JSON of the file (state key -> base64) and writes every entry through the encryption layer. It reads each entry back to verify it, and it prints only a count. It refuses when Redis already holds state, unless you give `-force`. It never changes the source file. After a successful import, you can delete the old state file.

Interrupted import: before the importer writes, it keeps a marker field (`_node-control-import`) in the hash and removes it last. The marker is unencrypted and holds only the key names, never values. If an import fails, the importer rolls back what it wrote. If the process stops before the end (restart, kill), the marker stays.

The next start (or `state-import`) finds the marker and deletes the listed keys and the marker. It then does one of these:

- It does the import again, when `STATE_IMPORT_FROM` names a file that exists.
- It exits with a non-zero code and a message that says that it cleaned up the interrupted import.

It never starts the node on partial state. To recover, set `STATE_IMPORT_FROM` to the old state file and restart. Alternatively, run `node-control state-import -from <file>`. State that the node itself wrote has no marker, and the app always treats it as complete.

Move from plaintext to encrypted Redis state: the encrypted store refuses plaintext values.

> **WARNING:** Use `-force` only if you accept the loss of the previous identity. `-force` replaces the whole identity. The marker lists the keys of the file plus every key already in the hash. The importer deletes the old extra keys before it writes the new keys. A failed or interrupted forced import leaves no real keys at all: the previous identity is gone, and the error says so.

Do one of these procedures:

- Export the state to a file in the JSON format above (field name -> base64 value). Then run `state-import -from <file> -force` with the key set.
- Delete the hash and let the node register again with `TAILSCALE_AUTH_KEY`. The node then gets a new identity.

The enrolment data can also be in Redis (`ENROLL_REDIS=1`, below). Without it, the SQLite database (`ENROLL_DB`) stays on the volume, because it is a database file and a Machine mounts one volume. The policy console history (`POLICY_DB`) is still a SQLite file on the volume.

### Enrolment in Redis

`ENROLL_REDIS=1` replaces the SQLite file, so the machine needs no volume for enrolment. Environment:

- `REDIS_URL` and `NODE_CONTROL_STATE_KEY`. These are the same variables as for the tailscale state. That key encrypts the records. The store refuses to start without the key, unless `STATE_ALLOW_PLAINTEXT=1`.
- `ENROLL_SECRET_KEY` (unchanged). The app derives subscription secrets from it, the device id and the epoch.
- `ENROLL_REDIS_KEY` (optional).

Layout under the prefix `P` (all in DB 0):

- `P:meta` is a hash. `seq` is the last device id. The store never uses an id again.
- `P:d:<id>` is one hash for each device, with no TTL. It holds the sealed name, owner, client and UUIDs. It also holds plain `expires_at`, `revoked`, `epoch` and the activity numbers below. Thus revoke, extend and rotate are single atomic commands.
- `P:t:<hash>` is one hash for each one-time link, **with a TTL**.
- `P:approvals` is sealed.
- `P:acks` holds acknowledged attention items: a login, an item id and a hash. It is not sealed, like the audit log.
- `P:audit` is a list that holds the audit log (see "The enrolment audit log").

The key of a link expires through its TTL, and every spend also checks the stored expiry. A spend is one Lua script (link key and device key). The script writes nothing unless all of these conditions are true:

- Both keys exist.
- The device is not revoked or expired.
- The link has a use left and did not expire. (A bare `HINCRBY` on an expired key would create it again without a TTL.)

Commands that the store sends: `EVAL` (never `EVALSHA`), `HGET`, `HGETALL`, `HINCRBY`, `HSET`, `HDEL`, `HEXISTS`. For the audit log, it also sends `LPUSH` and `LTRIM` in one `MULTI`/`EXEC` transaction, and `LRANGE`. The scripts also use `EXISTS`, `HGET`, `HDEL`, `HSET`, `HINCRBY`, `PEXPIRE` and `DEL`.

Nothing scans, selects a database or flushes. A Redis error is an error, never an empty set: the sync to the agents does not push when the store cannot read its data.

Move a SQLite database that exists: do one of these procedures.

- Set `ENROLL_IMPORT_FROM` to the file. A start with no enrolment data in Redis copies it one time, verifies the copy and logs counts only.
- Run `node-control enroll-import -from <enroll.db> [-force]`.

The import opens the file read-only and never changes it, so the previous release can still run against it. The import keeps ids, epochs, UUIDs and link hashes without change, so issued subscription secrets and one-time links continue to work. `-force` overwrites records with the same ids and never deletes others. An interrupted import leaves no device counter, so the store still reads as empty and you can run the import again. A copy that fails the read-back verification removes the counter again (when the store was empty before). The next start then imports again and does not serve a copy that was not verified.

> **WARNING:** Encrypt the output of both exports before you keep it anywhere. Treat it as a secret, because it holds device names, owners and credentials.

Backup and restore:

- `node-control enroll-export [-to <file>]` writes the devices, UUIDs and approvals as JSON (stdout by default). It does not include one-time links, because Redis cannot list them without a scan.
- `node-control enroll-import -json <file|->` restores such a file into an empty Redis and verifies the copy. `-` reads stdin, so you can send an encrypted backup through a pipe with no plaintext file. Give exactly one of `-from` and `-json`. The command checks the shape of the JSON first. It refuses unknown fields, duplicate ids, unknown modes and empty UUIDs, and error texts never echo the file.
- `node-control enroll-export -format sqlite -to <new file>` writes a new SQLite enrolment database. The SQLite store (and so a release without Redis support) opens it as it is. The id counter stays ahead of every id that the store ever issued. The command refuses a file that exists, and it creates the new file with mode 0600. Use it to roll back.
`scripts/enroll-backup.sh` wraps both for a Fly.io deployment (it needs `flyctl` logged in and `jq`). On another
platform, run the same two commands in the container and pipe through `sops` or `age` yourself:

```sh
scripts/enroll-backup.sh backup  <fly-app> backup.sops.json --sops           # or: --age <recipient>
scripts/enroll-backup.sh restore <fly-app> backup.sops.json --sops [--force] # or: --age-identity <file>
```

`backup` does these steps:

1. It runs `enroll-export` in the machine and keeps the output in memory. It never writes an unencrypted file.
2. It checks the JSON shape, and it checks that the JSON holds at least one device.
3. It encrypts the output with `sops` or `age`.
4. It writes the result atomically, never over a file that exists, with mode 0600.
5. It checks that no device UUID is left in the encrypted result.
6. It prints counts only.

`--plaintext` is for a throwaway file, and you must give it explicitly. With `--sops`, the file name decides which `.sops.yaml` creation rule applies. The key names of the JSON stay readable, because sops encrypts values only. Export `SOPS_AGE_KEY` (or your sops key source) before you run the script.

`restore` decrypts the data and sends it into `node-control enroll-import -json -` in the machine (stdin through `fly ssh console -C`). That command checks the shape, and writes and verifies the copy. Without `--force`, a store that already holds data refuses.

Run a backup after enrolment changes. It is a manual step until an automatic one exists. `make test-node-control-scripts` tests the script against a fake `fly` (it needs real `age` and `jq`, and no network).

## Node discovery

You do not keep a list of nodes. node-control looks at each headscale node at every refresh. It caches the result for 15 seconds, and the node list and the tailnet status share one headscale fetch.

1. node-control lists a node if the node has the tag `tag:exit`. The UI and API id of the node is its reported `name`.
2. A node can also have `tag:cloud-<provider>` (`yandex`, `oci`, `openstack`, `aws`, `fly`). The old name `selectel` gives the same provider as `openstack` (deprecated, removed by 1.0.0). That provider then finds the VM whose name equals the node name:
   - OCI finds it by name in the compartment.
   - OpenStack finds it by name in the project and region.
   - AWS finds it by its `Name` tag in the region. Terminated instances do not count.
   - Yandex finds it by name in the folder.
   - Fly finds it by app name.

   If the provider finds the VM, the node is controllable. If not, `error` shows on that node only. Without a cloud tag, the node is status-only.
3. Provider settings are per provider and come from the environment (table above), not from the node.
4. Headscale keeps offline nodes, so a stopped VM stays in the list and you can start it. A node that you delete from headscale goes from the list.
5. Duplicate registrations (`name-1` next to `name`) fold into one entry. The online entry wins.

### AWS permissions

The `aws` provider controls a node in one of two ways:

- A plain EC2 instance: the provider starts and stops the instance.
- An instance in an Auto Scaling group, as `terraform/modules/exit-node-vm/aws` makes it. To stop the node, the
  provider sets the group to 0 instances. To start it, the provider sets the group to 1 instance. A stopped node of
  this type has no instance. The next start makes a new instance, which joins the tailnet again with the same name.
  See [ADR 0001](../../docs/adr/0001-aws-exit-nodes-stop-by-scaling-the-group.md).

The provider finds the group from the instance, from the `asg` key in `nodes.json`, or from the name `<node name>-asg`.

Give node-control only the actions below. Limit the changes with a tag, so that node-control cannot change other
instances or groups:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {"Effect": "Allow", "Action": ["ec2:DescribeInstances", "autoscaling:DescribeAutoScalingGroups"], "Resource": "*"},
    {
      "Effect": "Allow",
      "Action": ["ec2:StartInstances", "ec2:StopInstances", "autoscaling:UpdateAutoScalingGroup"],
      "Resource": ["arn:aws:ec2:*:<your-account-id>:instance/*", "arn:aws:autoscaling:*:<your-account-id>:autoScalingGroup:*"],
      "Condition": {"StringEquals": {"aws:ResourceTag/headlamp-exit-node": "true"}}
    }
  ]
}
```

1. Put the tag `headlamp-exit-node=true` on each exit node instance or group. The `exit-node-vm/aws` module puts it on
   the group and on its instances.
2. Attach the policy to the role of the host that runs node-control.
3. If node-control runs outside AWS, attach the policy to a dedicated user, and set its keys as secrets.

The two describe actions do not support resource conditions, so they must have `"Resource": "*"`. They can read the
state of all instances and groups in the account, but they cannot change them.

### GCP permissions

The `gcp` provider (#214) starts and stops a GCE VM, as `terraform/modules/exit-node-vm/gcp` makes it. A stop keeps the
boot disk and the tailscaled state on it. So a start brings back the same headscale node (same id, name and IPs).
A preempted Spot VM is stopped, not deleted, and node-control can start it again.

The provider finds the VM by its name, in the project, in one call over all zones (`GCP_ZONES` narrows it). It acts only
on a VM with the label `headlamp-exit-node=true`: it refuses any other VM. A node block can pin the VM:
`"gcp": {"project": "<project>", "zone": "<zone>", "instance_name": "<name>"}`.

Make a custom role with only these permissions, for example `headlampExitNodeControl`:

```text
compute.instances.get
compute.instances.start
compute.instances.stop
```

Grant it **on each exit node VM**, not on the project. Then node-control cannot start or stop other VMs. IAM conditions
cannot read labels, so the label check in node-control is a second guard, not the boundary. The `exit-node-vm/gcp`
module makes this grant when you set `controller_member` and `controller_role`.

The lookup by name also needs `compute.instances.list` on the project. Grant it in a second role that has only that
permission. It reads the state of all VMs in the project, but it cannot change them. To avoid it, pin each node with
`"gcp": {"zone": ...}`: then the provider reads the VM directly and does not list.

1. The `exit-node-vm/gcp` module puts the label on the instance (not on the boot disk).
2. On GCE, give the roles to the service account of the host that runs node-control. No key is needed.
3. Outside GCP, for example on an AWS control host, use Workload Identity Federation. Make a workload identity pool
   with an AWS provider. Let the host's role use a service account with the roles. Set `GOOGLE_APPLICATION_CREDENTIALS`
   to the federation config file. Then no long-lived key is needed.
4. A service account key file also works. Keep it as a secret.

### Optional overrides: `nodes.json`

The file is optional. Files from the Python version continue to work. Start from [`testdata/nodes.example.json`](testdata/nodes.example.json). The image has no `nodes.json` (the page then uses the default title). Lay your file over `app/` at deploy time.

- `title`, `subtitle`: the page heading.
- `nodes.<id>`: an override for a discovered node, or an explicit node. Explicit blocks win over discovery. Keys:
  - `label`: the UI text.
  - `hidden`: `true` removes the node from the page and API.
  - `tailnetName`: its headscale name. The default is the id.
  - `provider`, plus a block with the name of the provider, which holds connection details.

  Blocks:

  | provider | block |
  |---|---|
  | `yandex` | `{"instance_name"}` or `{"instance_id"}`, with optional `"folder_id"`, and `"endpoint"` with `"iam_endpoint"` (both, https only) for a node in a separate installation |
  | `oci` | `{"region", "compartment_id", "instance_name"}` or `{"instance_id"}` |
  | `openstack` (or the old name `selectel`) | `{"region", "instance_name"}` or `{"instance_id"}`. For a node in a different OpenStack cloud, add `"cloud": "NAME"`, with a `NAME` from `OPENSTACK_CLOUDS` |
  | `aws` | `{"region", "instance_name"}` (the `Name` tag), `{"region", "instance_id"}` or `{"region", "asg"}` |
  | `fly` | `{"app"}` |
- `aliases`: `{"old-id": "node-name"}`, so that bookmarks and scripts with an old id continue to work.
- `tailnetTrack`: extra headscale names to include in `/tailnet/status`.

## Expiry warnings

node-control reads the expiry of the headscale nodes and pre-auth keys (#400). It shows these attention items on the
Overview:

| Item | When | Level |
|---|---|---|
| A node expires | The node expires in 14 days or less, or it has expired. | `waiting` for a tagged or infrastructure node, `info` for other nodes |
| An infrastructure node has an expiry date | An untagged infrastructure node has an expiry date, also more than 14 days away. | `waiting` |
| A recovery key expires | The newest reusable key of a recovery tag expires in 14 days or less, or it has expired. | `waiting` |

The rules:

- A node or key that never expires gives no item.
- An untagged node is infrastructure when it advertises an exit node or routes, or when `TAILNET_INFRA_NODES` names it.
  No person logs such a node in again. Register it with a tagged pre-auth key, because tagged nodes never expire.
- For each tag in `TAILNET_RECOVERY_KEY_TAGS`, only the newest reusable key that is not ephemeral counts. Thus an old
  key that a rotation replaced gives no item. One-time and ephemeral keys give no item.
- The Overview shows 20 node items at most, the nearest expiry first.
- A new expiry date or a new key ends an acknowledgement.
- The items have the same viewers as the warning about the headscale API key.
- If headscale does not answer, the module shows no expiry items. It changes nothing in headscale.

With login through OIDC, headscale can give personal devices an expiry date. Then each such device gives an `info`
item near its expiry. You can acknowledge these items.

## Expire a node

Use this action when the identity of a node is possibly compromised (#401). The section "Tailnet nodes" on the Nodes
page lists every headscale node: its name, its tags and its tailnet state. Only a caller with the nodes admin level
sees the section. A tagged caller gets 403.

When you expire a node, node-control does these steps:

1. It expires the node in headscale. The node goes off the tailnet at once.
2. If the node registered with a reusable pre-auth key that is still valid, it expires that key too. Thus that key
   cannot register the node again.
3. It writes the admin, the node and the time in the audit log (action `node.expire`). The Activity page shows the
   entry.

After this, the node can join the tailnet again only with a new one-time key ("Add a node"). node-control does not
delete the node record. To delete it, use headscale.

To expire a node, do these steps:

1. Open the Nodes page.
2. In "Tailnet nodes", find the node and click **Expire node**.
3. Read what stops. For example, the WireGuard peers of a tailguard node or the clients of a bridge stop.
4. Click the button with the name of the node, for example **Expire relay-1**.

> **CAUTION:** Do not expire the node of node-control (`tag:node-control`). If you do, the console stops until you
> register node-control again.

If headscale does not expire the reusable key, the page shows an error with the key id. Expire that key in headscale.

API: `GET /nodes/tailnet.json` lists the nodes, with `id` (a string), `name`, `tags`, `online`, `last_seen` and
`consequence`. `POST /nodes/tailnet/{hsid}/expire` with the body `{"name": "<name>"}` expires one node. The name must
be the current name of the node with that id, else the answer is 409. Both routes need nodes admin.

## API

- Pages: `GET /` (Overview) · `GET /nodes` · `GET /activity` · `GET /fleet`.
- Nodes: `GET /nodes.json` · `GET /status` · `GET /nodes/{id}/status` · `POST /nodes/{id}/start` · `POST /nodes/{id}/stop`.
- Tailnet nodes (admin): `GET /nodes/tailnet.json` · `POST /nodes/tailnet/{hsid}/expire` (see "Expire a node").
- Other: `GET /fleet.json` · `GET /tailnet/status` · `GET /healthz`.

With `ENROLL_DB` or `ENROLL_REDIS=1`, these are also available: the `/enroll` admin pages and API on `:80`, and the public `/e/<token>` and `/sub/<secret>` on `:8081`.

### Fleet (#195)

`GET /fleet.json` (Overview view permission) is one read-only report of the versions and the state of every part:

- `node_control`, `headscale` (from headscale's `/version`, no API key), `tailscale_pin` (the tailscale.com module of node-control, which the image build checks against `TAILSCALE_VERSION`).
- `nodes`: every tailnet node with its tailscale version. `status` compares it with the pin: `current`, `older`, `newer` (a later patch), `ahead` (a later minor release) or `unknown`. Every node that is `ahead` is an Attention item (#528), because the e2e suites test the pinned headscale only with the pinned tailscale. A server (tagged node) that is `ahead` is also a problem. A person's device is a note, since it updates itself. node-control reads the version from its own tailnet node (`Hostinfo.IPNVersion` through WhoIs). Nothing is sent to the nodes.
- `bridges`: every bridge with its agent and xray version, as the agent last reported them in `/v1/info` (`info_at`), and its sync state. An agent before 0.16.0 reports no version.
- `funnel`: the build version of the funnel ingress from its last state report. `stale` is true when that report is older than 90 s.
- `problems`: what needs action. Examples: a part that does not answer, or an active bridge that is offline or out of sync. Also a funnel ingress that does not report or reports errors. Also a server (tagged node) on a tailscale older than the pin. A person's device on an older tailscale is not a problem: it updates itself. `notes`: worth a look, not a failure.

The Fleet page (`/fleet`, in the configure group) shows the same report. `scripts/fleet-check.sh` prints it as a table and exits 1 when `problems` is not empty (`make fleet-check` in a site repo).

**Compatibility (#300).** node-control compares the interface version that each component reports with its own
compatibility matrix (see VERSIONING.md, "Interface versions and the compatibility matrix"):

- Each active discovered bridge, the funnel ingress and each task runner gets `compat` in `/fleet.json`. Its `state`
  is `ok`, `incompatible` or `unknown`, with `reported`, `accepted` and a `hint`.
- `runners` lists the task runners that answered a health check, with their `compat`.
- An `incompatible` part is a problem and an Attention item, with the action to take. It is "Waiting", or
  "At risk" with `COMPAT_STRICT=true`.
- An `unknown` part (a component before 0.18.0) is a note. With `COMPAT_STRICT=true` it is refused (#322), so it is a
  problem and an "At risk" item too. A bridge whose agent has not answered `/v1/info` yet is not checked.
- `compat_strict` says whether `COMPAT_STRICT` is on.

A component that did not change in a release does not need to be redeployed. The check tells you when the mix that you
run no longer works together.

Start and stop are idempotent. A provider failure shows as `error` on that node only.

## Enrolment (optional)

Set `ENROLL_DB` or `ENROLL_REDIS=1` to turn on user enrolment for a REALITY bridge proxy. The binary then serves a second, public enrolment listener next to the admin app. Both bind to the tailnet address only:

| port | serves | reachable by |
|---|---|---|
| 80 | admin app, with the `/enroll` admin pages | operators on the tailnet |
| 8081 | public enrolment | the bridge proxy only (restrict it in the tailnet ACL) |

Environment (secrets in the secret store of your platform, the rest in the environment):

- `ENROLL_DB`: the path of the SQLite database: `/var/lib/tailscale/enroll.db`. It must be on persistent storage, or a deploy removes it. On Fly.io, a Machine mounts only one volume, so use the current `tailscale_state` volume (mounted at `/var/lib/tailscale`, see above). Do not create a second volume. The snapshots of that volume then also hold the enrolment database. The database holds device names and owners, but not the subscription secrets, which the app derives from `ENROLL_SECRET_KEY`. Treat the snapshots accordingly. Back up the database with `sqlite3 ... .backup` before risky changes.
- `ENROLL_REDIS=1`: keep the enrolment data in Redis (next subsection). The app then does not use `ENROLL_DB`.
- `ENROLL_CONFIG`: the path of a JSON file that describes the bridge nodes (shape below). Keep the real file in your private repo and overlay it.
- `ENROLL_SECRET_KEY`: at least 16 bytes. It derives the subscription secrets and the per-bridge credentials. A change to it invalidates both (see "Credentials per bridge").
- `AGENT_URL`, `AGENT_TOKEN`: the address and bearer token of the agent of the first bridge (the old single-host setup). Further bridges use `agent_url` in their entry (or node-control finds them through headscale) and `AGENT_TOKEN_<NAME>`.

- `ENROLL_ALLOWED_HOSTS` is optional for the core. It is required, and must not be a bare `*`, when the policy or tasks module is on. It holds comma-separated Host header values that the admin app accepts, for example `node-control.<tailnet-domain>,<tailnet-ip>`. Any other Host gets `400`. These are the same rules as `TrustedHostMiddleware` of Starlette, applied to the whole admin app on port 80. Set it: it prevents access to the admin API by a malicious web page, through DNS rebinding in the browser of an operator. List every name and IP that you use to open the page.

### `enroll.json`

The file gives one or more bridge nodes. Each entry is a bridge host with its own agent. A device gets a credential on every active bridge, and the phone profile lists them all.

```json
{
  "profile_name": "tunnel",
  "link_host": "link.example.invalid",
  "ingresses": [
    {"name": "default", "host": "ingress-1.example.invalid", "public_key": "<reality-public-key>",
     "short_id": "<short-id>", "uuids": "base"},
    {"name": "ingress-2", "host": "ingress-2.example.invalid", "public_key": "<reality-public-key-2>",
     "short_id": "<short-id-2>", "uuids": "derived", "agent_url": "http://192.0.2.10:9000",
     "token_env": "AGENT_TOKEN_SECOND"}
  ]
}
```

- Top level:
  - `ingresses`: 1 to 8 entries, required.
  - `link_host`: required with more than one bridge. With one bridge, the default is the `host` of that bridge.
  - `profile_name`: the label of the imported profile. The default is `tunnel`.
  - `clients`: the apps that the self-service app picker shows, in this order (#241). See "Client apps and profile formats". Without it, the picker shows all apps of the catalog, without store links. The old single-host file also accepts it.
  - Unknown keys are an error.
  - `urltest`: optional. How a device profile chooses between bridges (#313). See "Bridge selection in device profiles".
- Required keys of each entry:
  - `name`: `^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`, unique.
  - `host`: a unique DNS name.
  - `public_key`.
  - `short_id`.
  - `uuids`: see below.
- Optional keys of each entry:
  - `sni`: the default is `host`.
  - `port`: the default is 443.
  - `agent_url`: `http(s)://host:port`. Without it, the first entry uses `AGENT_URL`. For the others, the app uses headscale to find the `tag:ingress` node with the name of the entry, agent port 9000.
  - `token_env`: the name of the token variable, `^[A-Z][A-Z0-9_]{0,63}$`. The default is `AGENT_TOKEN_<NAME>`, and for the first entry also `AGENT_TOKEN`.
  - `node`: the tailnet name of the machine that runs the bridge, a lowercase DNS name. It is necessary when it is different from `name`. Otherwise, the stopped check, the online flag and the Nodes page match the bridge by name.
  - `intermittent`: `true` or `false`. The default is `false`. See "Intermittent bridges".
  - `hy2_port`: the UDP port of the Hysteria 2 inbound of the bridge (#110), 1-65535. Without it the bridge has no Hysteria 2. A discovered bridge publishes it in `/v1/info`.
  - `xhttp`: the XHTTP inbound of the bridge behind an HTTP edge (#520). Its keys are `edge_host` (a DNS name) and `path` (`/` and 16-64 letters or digits). The optional `data_key` is an `X-` header name, default `X-Data`. The optional `max_each_post_bytes` is 1000-24000, default 12000. A discovered bridge publishes it in `/v1/info`. Only Clash profiles and the `uri-xhttp` list of Happ use it. In a Clash profile, each mode then gets a fallback group: the direct bridge first, then the edge.
  - `tailnet_access`: `"off"`, `"all"` or `"grants"`. The default is `"off"`. See "Tailnet access through a bridge" and "Tailnet grants". Only `enroll.json` and the console can set it. A discovered bridge cannot give it to itself.
  - `group`: a neutral label, with the same pattern as `name` (#313). See "Bridge selection in device profiles".
- `sni`, `short_id` and `public_key` must equal these values of the `reality-ingress` role: `reality_sni`, `reality_short_id` and the public half of `reality_private_key` (`xray x25519 -i <private>`). `port` must equal its `ingress_listen_port`.
- `link_host` is the host of subscription URLs and one-time links. Phones fetch `https://<link_host>/sub/<secret>` and `/e/<token>`. Thus the name must resolve to a bridge whose front serves it and proxies to `:8081` of node-control, with a certificate for it. Prerequisite: before you enrol the first device, make DNS for `link_host` available, and a certificate that works on the bridge that it points at. The front of every bridge must be able to serve it, so you can fail over if you move the name to another bridge.
- The old single-host file has `host`, `public_key`, `short_id`, `sni` and `port` at the top level, and no `ingresses`. It still loads as one bridge with the name `default` and `"uuids": "base"`, and uses `AGENT_TOKEN`. A file with both shapes is an error.

### Bridge selection in device profiles

With more than one bridge, a device profile has one test group (sing-box `urltest`, Clash `url-test`) for each mode.
The app tests every bridge of the group and uses the fastest one. Without the options below, the profile is the same
as in earlier releases.

The optional top-level `urltest` object tunes the test (#313):

| Key | Value | Default |
|---|---|---|
| `tolerance` | The latency difference in ms that makes the app move to a faster bridge, 0 to 1000. 0: always the fastest. | 50 |
| `interval` | How often the app tests the bridges, a duration in whole seconds from `30s` to `24h`, for example `"5m"`. | `"3m"` |
| `url` | The http(s) URL that the app tests each bridge with. | `https://www.gstatic.com/generate_204` |
| `strategy` | Clash and mihomo only: `"round-robin"` or `"consistent-hashing"`. Each group of bridges becomes a `load-balance` group with that strategy. | none: `url-test` |

sing-box has no load-balance strategy. Its profile always uses `urltest`, and ignores `strategy`.

With `group` on bridges, the profile has one test group for each group of bridges, in each mode, and one top-level
group over these groups. The app picks the fastest group, and in it the fastest bridge. A bridge without `group` is in
the group `default`. The groups are in the order of their first bridge.

```json
{
  "link_host": "link.example.invalid",
  "urltest": {"tolerance": 80, "interval": "2m"},
  "ingresses": [
    {"name": "ingress-1", "group": "group-a", "host": "ingress-1.example.invalid", "...": "..."},
    {"name": "ingress-2", "group": "group-a", "host": "ingress-2.example.invalid", "...": "..."},
    {"name": "ingress-3", "group": "group-b", "host": "ingress-3.example.invalid", "...": "..."}
  ]
}
```

Things to know:

- The app tests the bridges again at each `interval`. It does not follow a move to another network at once.
- Only new connections move to a new bridge. A connection that is open stays on its bridge.
- The bridge decides where the traffic of the direct lists leaves: from the bridge itself, not from the device.
- A change applies to a device at its next subscription update. A bad value stays on a device for that time, and so
  does the fix. Test a change on one device first.
- There is no per-device choice of a group. A person can still select one outbound by hand in the app.
- `make test-profile-clients` checks the profile goldens with the real sing-box and mihomo, on docker.

### Bridge selection console

The console page **Bridge selection** (`/enroll/selection`, #314) changes the bridge selection without an edit of
`enroll.json` and without a redeploy. The page is off by default.

To turn it on, set `ENROLL_SELECTION_UI=1` and restart node-control. Without it, the page, its API and the top bar
entry are not there, and node-control does not use stored values. Then each profile is the profile of `enroll.json`.

What you can change:

- The `urltest` values: `tolerance`, `interval`, `url` and `strategy`. The limits are the same as in `enroll.json`.
  The strategy `url-test` removes a `strategy` of `enroll.json`.
- The `group` of each bridge. An empty group removes the group of `enroll.json`.
- The order of the bridges in the profile.
- **Drain**, for each bridge. New profiles do not have a drained bridge. The credentials stay on the bridge. You
  cannot drain all bridges.

What you cannot change: the host, public key, short ID, SNI, port and tokens of a bridge. These come only from
`enroll.json` and from the approval of a discovered bridge.

Each value has one source. The page shows the source of each value:

| Source on the page | Meaning |
|---|---|
| console | A value from this page. It has priority. |
| enroll.json | No console value. The value comes from `enroll.json`. |
| default | No console value and no value in `enroll.json`. The built-in default applies. |

To change a value, do these steps:

1. Change the value on the page.
2. Click **Preview**. node-control validates the values. If `sing-box` is on the `PATH`, node-control also does
   `sing-box check` on a profile of a test device. The page shows each change with its old and new value and source.
   It also shows the selection groups of the sing-box and Clash profiles.
3. Click **Apply**. **Apply** is available only after a preview of the same values.
4. Test the change on one device: refresh its subscription in the app.
5. If the change is bad, click **Revert last change**. This goes back one step. A second revert is not possible.

> **WARNING:** A change applies to all devices, each at its next subscription update. A bad value stays on a device
> until that update, and the revert does too. Test each change on one device first.

The audit log records each preview (`selection.preview`), apply (`selection.apply`) and revert (`selection.revert`).
Each entry has the caller, the time, and the old and new values. See "The enrolment audit log".

Permissions: the page and `GET /enroll/selection/state` need `enroll.view`. Preview, apply and revert need
`enroll.admin`.

The values are in the table `selection_doc` (SQLite), or in the hash `<prefix>:selection` (Redis, sealed like the
tailnet grants). They are not part of `enroll-export` or of the backup.

#### Write the console values to `enroll.json`

Console values that are not in git can drift from the site repo. To prevent this, write them back to `enroll.json`
with `scripts/bridge-selection.sh`. It works like `headscale-policy.sh pull`. Run it from a tailnet node whose user has
`enroll.view`:

```sh
NODE_CONTROL_URL=http://node-control.<tailnet>:8080 scripts/bridge-selection.sh diff --file site/enroll.json
NODE_CONTROL_URL=http://node-control.<tailnet>:8080 scripts/bridge-selection.sh pull --file site/enroll.json
```

- `diff` shows the change, and exits 1 when the file is different.
- `pull` writes the top-level `urltest` object (only values that are not built-in defaults), the `group` of each
  bridge and the order of `ingresses`. It does not change other keys.
- `enroll.json` has no drain key. `pull` keeps a drained bridge in the file and shows a note. Remove the bridge from the
  file yourself if necessary.
- The command reads `GET /enroll/selection/export`. Exit codes: 0 no change or written, 1 difference (`diff`), 2 usage
  or a bad file, 3 remote failure.

After you deploy the new `enroll.json`, revert the console values, or apply empty values, so that `enroll.json` is the
source again.

### Intermittent bridges

`"intermittent": true` is for a bridge that you expect to come and go. While its agent is `unreachable`, Attention shows an info item in place of a critical one. Its row on the Nodes page has no At risk state, and the lamp does not count it. Every other sync failure (`unauthorized`, `rejected`, `conflict`, `error`) stays critical, because a reachable agent that refuses credentials is a real problem.

**Bridge path self-test (#196).** The agent of each bridge checks every minute that a request through its exit node
gets an answer (`GET /v1/egress`, see the ingress-agent README). When it fails, Attention shows a critical item
"`<bridge>` cannot reach the internet through its exit node", with the error. Clients of such a bridge connect and get
no reply, though the bridge is in sync. `GET /enroll/ingresses` has the result of each bridge in `egress`. An agent
before 0.15.2 has no self-test, and node-control then shows nothing for it.

**Bridge path check.** The agent of a bridge can also run a path check, which is off by default. It tests the
path from the bridge network to the control host (`GET /v1/pathcheck`, "Path check" in the ingress-agent README). When at least one
agent reports it, the overview shows the system line "Bridge paths". The line counts the bridges that reach the control
host cleanly, and the bridges of each other class. `GET /enroll/ingresses` has the result of each bridge in `pathcheck`.

On the Nodes page, the detail of a bridge shows its path check under "Path to the control host" (#424):

- The class of the last run and, for a bad class, what it means.
- Since when the class has been the same, and the number of runs in a row with this class.
- The count of each class over the history of the agent (24 hours).
- The findings of the last run, each with what it means.

`GET /enroll/ingresses` gives the text of each class in `pathcheck_text`. The page shows a class only when its name
has 1 to 32 lowercase letters and hyphens and starts with a letter. It gets the text of the class from node-control. Thus a bridge host
cannot put text into the console. A class that node-control does not know shows by name only.

A bridge with the same bad class in two runs in a row gets an Attention item. The title is "`<bridge>`: path to the
control host is `<class>`". A class that cuts the bridge from the tailnet gives a critical item. `throttled`,
`stalled`, `transfer-failed`, `udp-blocked`, `derp-only` and `edge-uplink-bad` give an info item.

> **WARNING:** Mark a bridge as intermittent only if you accept this risk for it. `unreachable` over the tailnet does not prove that the bridge no longer serves clients. Its tailnet connection can be down while its front still accepts connections. Revocations and extensions that you make during that time are then not in effect on it. A revoked device can continue to work there until the agent answers again.

A bridge that you stopped at its provider does not need this setting. It serves nobody, and it is already an info item.

### Tailnet access through a bridge

By default, a client of a bridge cannot reach the tailnet. The agent blocks tailnet and private addresses for every credential (#132).

`"tailnet_access": "all"` on a bridge changes this for the clients of that bridge. Every credential that node-control pushes to the bridge then has a tailnet grant. The agent sends the tailnet addresses of these clients to the outbound `via-tailnet`. This outbound is the SOCKS port of the bridge's tailscaled. Private addresses that are not on the tailnet stay blocked. The kernel backstop on the bridge stays the same, because xray dials only the loopback SOCKS port.

The headscale ACL decides which tailnet hosts answer. node-control makes one rule for this: `accept`, source `ENROLL_INGRESS_TAG`, destinations `ENROLL_TAILNET_DST`. To apply it, do these steps:

1. Set `ENROLL_TAILNET_DST`, for example `tag:lan:*`.
2. Set `"tailnet_access": "all"` on the bridge, and restart node-control.
3. Send `POST /enroll/tailnet-acl` with the body `{}`. node-control sends the rule to the policy console as one change. The answer has the `change_id`.
4. Confirm the change in the policy console. If you do not confirm it, the console reverts it at the deadline.

`GET /enroll/tailnet-acl` shows the rule and its status: `in_sync`, `out_of_sync`, `no_console` or `not_plain_json`. When no bridge grants access, the same `POST` removes the rule. The policy console must be active (`POLICY_DB`). Without it, add the rule to the policy yourself.

A client reaches a tailnet service by its name only when the tailnet DNS module is on. See "Tailnet DNS module".

> **WARNING:** The rule applies to every node with the source tag. Thus, all bridges with that tag can reach the destinations through their own SOCKS port. A client of a bridge with `"off"` still cannot reach them, because its agent blocks the tailnet.

NOTE: `"all"` is deprecated. It stays supported in 0.x. Use `"grants"` for new bridges, and use "Convert to grants" for a bridge that has `"all"`.

### Tailnet grants

With `"tailnet_access": "grants"` (#139), a client of the bridge can reach only the tailnet targets that its device holds. A bridge in grants mode ignores `ENROLL_TAILNET_DST`.

A **target** is a name for a set of ACL destinations. Write the targets once in `enroll.json`, at the top level:

```json
"tailnet_targets": [
  {"name": "nas", "dst": ["tag:nas:445,22"]},
  {"name": "printer", "dst": ["100.64.0.20:631"]}
]
```

`dst` uses the headscale ACL syntax: a tag, a host or an address, then `:` and the ports. `*:*` is not accepted. There are at most 32 targets. You can also add targets on the bridge page of the console. A target from `enroll.json` cannot be changed in the console.

A **grant** gives one subject one target on one bridge. The subject is one of these:

- A device.
- An owner. The grant applies to all devices of the owner, also to devices that the owner enrols later.
- A group (`group:<name>`). The grant applies to the devices of each OIDC-enrolled person who is in the group now. It needs `OIDC_GROUP_GRANT_HOURS` (see "Group grants"). Without it, node-control keeps the grant, but the grant gives no access, and the bridge page shows it as "not resolved".

#### Group grants

With `OIDC_GROUP_GRANT_HOURS` set to a value N that is more than 0 (#461), node-control resolves the grants to `group:<name>`:

- At each sign-in on `/me`, node-control stores the values of the groups claim (`OIDC_GROUPS_CLAIM`) with the person. With `OIDC_ALLOWED_GROUPS`, it stores only the allowed values. It stores at most 64 values.
- Each re-check at the identity provider (`OIDC_RECHECK_MINUTES`) stores the groups again, if the answer has an ID token. An answer without an ID token does not change the stored groups.
- A grant to `group:<name>` matches a device when the owner of the device (`oidc:<subject>`) has the value `<name>` in the stored groups. A grant subject without the `group:` prefix also matches the bare value.
- The stored groups stop counting when they are older than N hours. They also stop when the person signs out on `/me`, or when an administrator locks the person. After a sign-out, only a new sign-in stores the groups again. Thus a person who leaves the group loses the access at the next re-check, or N hours after the last sign-in or re-check.
- The bridges get the change at the next sync, at most 5 minutes later.

The bridge page shows each group grant with the number of active devices whose owner is in the group now.

NOTE: A person without a refresh token is not checked again. The groups of this person stop counting N hours after the sign-in. The person must sign in on `/me` again to keep the access.

The bridge sees only credential uuids and opaque group ids. It never sees device names, owners or target names.

#### Grant groups

The credentials with the same set of targets form a **grant group**. Each group has the tag `tag:ingress-g-<8 hex>`. The 8 hex characters are a hash of the sorted target names, so the tag does not change and does not show the names.

Each group has its own tailnet identity on the bridge: one more userspace tailscaled with its own SOCKS port, from `127.0.0.1:1056`. The ACL thus sees a different source for each group, and it is the real limit. The agent sends the tailnet addresses of the group's credentials to the outbound `via-tailnet-<group id>`. A bridge can serve at most 8 groups. The groups after the eighth get no tailnet access, and the console shows an error.

The bridge page shows each group with its status:

| Status | Meaning |
|---|---|
| `needs provisioning` | The bridge has no SOCKS instance for the group. Its credentials get no tailnet route (deny by default). |
| `pending ACL` | The live policy does not have the rule of the group, or has a different rule. |
| `ok` | The bridge has the instance, and the policy has the rule. |
| `over the limit` | The bridge already serves 8 groups. |

To give a new group access, do these steps:

1. Give the grants on the Devices page.
2. On the bridge page, read the tag of the new group.
3. Make a pre-auth key with that tag. Add the tag to `tagOwners` with the same owners as `ENROLL_INGRESS_TAG`.
4. Add the group to `socks_grant_groups` of the bridge host, with its key. See the `tailscale-userspace-socks` role.
5. Run the playbook. The group status changes from `needs provisioning` after the next sync.
6. On the bridge page, push "Apply through policy console".
7. Confirm the change in the policy console.

#### Generated ACL rules

node-control makes one rule for each group: `accept`, source the group tag, destinations the union of the `dst` of its targets. It also makes one `tagOwners` entry for each group tag. This entry has the owners of `ENROLL_INGRESS_TAG`. node-control changes only the phase 1 rule and the rules whose source starts with `tag:ingress-g-`. It removes the rules of groups that no credential holds.

`GET /enroll/tailnet-acl` shows the preview: the rules to add, change and remove (`changes`). `POST /enroll/tailnet-acl` sends all of them, with the phase 1 rule, as one policy change. Confirm or revert it in the policy console. The status `no_tag_owner` means that the policy has no `tagOwners` entry for `ENROLL_INGRESS_TAG`.

#### Rights and audit

To read the grants, a user needs `enroll.view`. To change them, a user needs `enroll.admin`. Each change goes to the audit log, with the actions `tailnet.mode`, `tailnet.target`, `tailnet.target_remove`, `tailnet.grant` and `tailnet.convert`.

#### API

| Request | Body | Effect |
|---|---|---|
| `GET /enroll/tailnet-grants` | | Targets, grants, and for each bridge the mode, the groups with their status, the group subjects with their number of matching devices (`resolved`), and the subjects that are not resolved (`unresolved`). |
| `POST /enroll/tailnet-grants/mode` | `{"bridge", "mode"}` | Sets `tailnet_access` of the bridge in the console. This value overrides `enroll.json`. |
| `POST /enroll/tailnet-grants/targets` | `{"name", "dst"}` | Adds or changes a console target. |
| `DELETE /enroll/tailnet-grants/targets/{name}` | `{}` | Removes a console target and its grants. |
| `POST /enroll/tailnet-grants/subject` | `{"bridge", "kind", "subject", "targets"}` | Sets the targets of one subject on one bridge. `kind` is `device` (subject: the device id), `owner` or `group`. An empty list removes the grants. |
| `POST /enroll/tailnet-grants/convert` | `{"bridge"}` | The one-time migration from `"all"`, see below. |

The grants are not in the enrolment export. After a restore, no device has a grant until you give the grants again.

#### Migration from `"all"`

node-control does not change a bridge with `"all"` automatically. To move it to grants, do these steps:

1. On the bridge page, push "Convert to grants". node-control makes the target `all` from `ENROLL_TAILNET_DST`. It gives the target to every active device on that bridge, and sets the bridge to `"grants"`. Thus the access does not change.
2. Provision the new group and apply the ACL, as in "Grant groups".
3. Make the grants smaller on the Devices page.

### Credentials per bridge (`uuids`)

`uuids` is required on every bridge in the list shape. There is no default, because a value that depends on the other entries would change meaning when you add or remove one.

- `"base"`: the stored UUIDs of the device are the credential on this bridge. At most one bridge can use it: the bridge that exists today.
- `"derived"`: node-control computes the credential for each bridge and device mode with HMAC-SHA256, with `ENROLL_SECRET_KEY` as the key. Thus a credential from one bridge is useless on the others. A compromised bridge cannot compute the values of any other bridge.

Migration from the single-host file: write the list shape as follows.

1. Write the bridge that exists as an entry with `"uuids": "base"`. Its name does not matter for `base`: use `default` or any other name.
2. Write every new bridge as `"derived"`.

Phones continue to work without change, because their credential on the old bridge did not change.

Consequences to plan for:

- The bridge NAME is part of a derived credential. If you rename a `derived` bridge, you rotate its credentials, and phones need a new profile.
- If you change the order of entries, no credential changes. But the FIRST entry owns the `AGENT_URL` / `AGENT_TOKEN` fallback and the link view (key, short id and sni for import links). Thus, if you move another entry to the top, those variables reach a different agent.
- A rotation of `ENROLL_SECRET_KEY` invalidates the subscription secrets AND every derived credential. Publish the profiles again and enrol them again. `base` credentials survive.
- If you remove an entry from the file, the sync to it stops. That bridge keeps its last credential set, and a later revocation does not reach it. Take the host down or wipe its agent first.

### Sync with the bridge host

Every create, revoke or extend pushes the full credential set to the agent. A reconcile loop tries again every 5 minutes.

Activity (no connection log, no client addresses): each device row shows two values.

- **Enrolled** shows when a one-time link of the device was last spent, and how often.
- **Last connected** shows when its traffic last increased. The row of a person or an owner shows the newest
  value of its devices.

The profile downloads are a third value (#436). node-control records the first and the last download of the
profile of a device (`GET /sub/<secret>`). It keeps two times, and no address and no user agent. A link preview does not
count. The download is the sign that an app is set up. A device made on the self-service page has no one-time
link, so this is the only sign for it.

The state of an active device:

- **Not set up**: no link was spent, the profile was never downloaded, and the device has no traffic.
- **Set up, no traffic yet**: the app has the profile, but the device has no traffic yet.
- **Active**: the device had traffic.

A link spend marks the device in the same step as the spend (one SQLite transaction, one script on Redis). The app derives Last connected from the traffic totals that the agents already report. It looks every 5 minutes (and at each page load) and records the time when the total of a device increased since the previous look.

The counters reset when xray restarts (the agent restarts it whenever the credential set changes). Thus a total that fell but is above zero also counts as activity since the reset. The first look at a device only gives the baseline. The app skips a look at which a bridge did not answer, because the absent counters would read as a reset. The resolution is therefore about 5 minutes. A device that was active only while node-control was down shows nothing for that time.

`GET /enroll/devices` rows carry `enrolled_at`, `enrol_count`, `last_active`, `profile_at` and `profile_last`
(unix seconds, 0 = never). SQLite databases get the columns on open. Redis device records without them read as
0. JSON and SQLite exports and imports carry them.

The device drawer: click a device name on the Devices page. `GET /enroll/devices/{id}` gives the data. It has no
connection log and no client address. It shows:

| Part | Contents |
|---|---|
| Profile | The first and the last download, and the format of the last download (`profile_format`) |
| Bridges | For each bridge: the traffic of the device, and the credential state |
| Tailnet devices | For a self-enrolled person only: the headscale nodes of the person (name, online, last seen) |
| Timeline | Created, link issued, link used, profile downloaded, last traffic, extended, revoked |

The credential state is `current` when the bridge accepted a push read after the last create, extend or revoke of
the device. It is `pending` when it did not, or when the sync of the bridge is pending. It is `unknown` when the bridge
accepted no push after the start of node-control. Each device has the columns `profile_format`, `created_at`,
`invited_at`, `extended_at` and `revoked_at`. A device made before these columns has 0 in them, and the drawer shows
no time for these events.

The **Traffic** column shows the counters since each bridge last restarted them (on a credential change). It is
marked **Traffic (partial)** when a bridge did not answer, so an empty value means no traffic only when all
bridges answered (#436).

Above the table, the **Bridges** strip has one line for each bridge (#438). Use it to find out if the problem of a
user is a bridge problem. Each line shows:

- The sync: in sync, or pending with the reason and the start time.
- The agent: if it answered the traffic read of this page load, and the time of its last answer. An answer is a
  traffic read or a push. The node-control service keeps this time in memory only. After a restart, the time is
  empty until the agent answers.
- The egress self-test (#196): OK, the error, or "not reported".
- The class of the path check (#411): `ok`, the bad class, or "off".

A line is red when the sync is pending, the agent did not answer or the egress self-test fails. A line is amber
when the path check gives a class that is not `ok`. The strip shows no connection log and no client addresses.

`GET /enroll/devices` gives the same data in `bridges`, with one object for each bridge. Each object has `name`,
`sync`, `answered`, `last_answer`, `egress` and `pathcheck`. `last_answer` is in unix seconds (0 = none). `egress`
and `pathcheck` are `null` when the agent does not report them.

The buttons of a row depend on its state, so the page shows no useless button:

- A revoked device has only Delete.
- An expired device has Extend and Revoke.
- An active device that is not set up has New link, Extend and Revoke. A device made on the self-service page
  gets no New link: its person adds the app from the self-service page.
- An active device that is set up has Extend and Revoke (it has its profile).

`POST /enroll/devices/{id}/links` answers `409` for a revoked or expired device, because a link for it would exist and never work.

Delete: `DELETE /enroll/devices/{id}` (JSON content type, like the other changes) permanently removes a **revoked** device with its UUIDs and links.

- node-control refuses an active or merely expired device with `409` ("revoke the device before deleting it").
- It refuses an unknown id with `404`.
- It never issues the id again.
- It pushes nothing to an agent (it only ever sends active devices).
- The `/enroll` page hides revoked devices by default ("Show revoked devices (N)", remembered in the browser). It offers only a Delete button on a revoked row.
- On Redis, the delete is one guarded script (`DEL` on the device key only when the key exists and the device is revoked). Links of the device expire on their own TTL and cannot be spent after the delete.

node-control logs a failed push (exception class, and the HTTP status for HTTP failures, never payloads or credentials). It classifies the failure for each bridge:

- `unreachable`: no connection.
- `unauthorized`: 401/403, `AGENT_TOKEN` mismatch.
- `rejected`: other non-2xx, typically 503, because xray refused the generated config.
- `conflict`: 409.
- `error`: an unexpected exception in the loop.

`GET /enroll/devices` returns `{"devices": [...], "sync": {"pending": bool, "state": "...", "since": <unix>|null}}`. Create, revoke and extend responses carry `sync_pending` and `sync`.

While `pending`, the `/enroll` page shows a banner: "bridge host out of sync since <time>: <state>". Until it clears, revocations and extensions are not in effect on the bridge host. node-control never pushes a store with no devices (state `empty`). The agent would refuse an unconfirmed empty set, and an empty store must never wipe the agent.

Every bridge has its own sync state and gets its own credential set (the derived credentials for a `derived` bridge). A failure on one bridge never fails the operation. node-control records a create, revoke or extend first and answers success. The response and the page show the bridge that is behind (`sync` aggregates, and `GET /enroll/ingresses` has one row for each bridge). The reconcile loop tries that bridge again.

> **WARNING:** Do not think that a revocation is complete while a bridge is behind. A revocation never blocks on an unreachable bridge. Until that bridge is back, the revoked credential still works there. The banner and the per-bridge rows tell you which bridge.

node-control merges traffic figures for each device across the bridges. When a bridge with a pending sync answered nothing, `stats_partial` is `true` and the page marks the column `Traffic (partial)`: the numbers are a lower bound.

### Discovered bridges, approval and slow agents

node-control discovers nodes with the tag `tag:ingress` in headscale that `enroll.json` does not list, and shows them on the `/enroll` page. Discovery needs `link_host` in the file and `HEADSCALE_API_KEY`. The discovery line on the page says why discovery is off.

The app asks each discovered bridge for its public parameters: `GET /v1/info` on its agent, with the bearer token `AGENT_TOKEN_<NAME>`, where `<NAME>` is the node name. The app uses a discovered bridge only after the operator approves it. The approval pins the fingerprint of its published parameters AND the headscale node id that published them. Discovered bridges always use derived credentials. Approvals are in the enrolment database.

States of a row:

- `configured`: listed in `enroll.json`, approved by definition.
- `pending`: never approved.
- `approved`.
- `changed`.
- `unreachable`.
- `no token`.
- `invalid`.

To add a bridge, do these steps:

1. Deploy the host with the `reality-ingress` and `ingress-agent` roles.
2. Give its agent its own token, and set the `INGRESS_*` values so that `/v1/info` answers.
3. Make sure that its front serves `link_host` (see "Compromised bridge").
4. Register the node in headscale with `tag:ingress` and a name that fits `^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`. This name becomes the bridge name.
5. Pin the name with `headscale nodes rename <id> <name>`. Use a name that the hostname of the machine does not produce. Otherwise, headscale follows a hostname change. `headscale nodes list` shows the id, addresses and names.
6. Set the token as a secret with the name `AGENT_TOKEN_<NAME>` and redeploy node-control. Alternatively, use an `enroll.json` entry (see above), which needs no approval.
7. Open `/enroll`. The bridge shows as `pending`, with these values:
   - Its host.
   - The node id.
   - The tailnet address and names.
   - A short prefix of its public key and short id.
   - A short prefix of its machine key.
   - A fingerprint.
8. Compare the node id, address, name and machine key with `headscale nodes list`.

   > **WARNING:** Make sure that the node itself is the node that you registered. An impostor that holds the name can publish the public values of the real bridge.

9. Use a channel that you trust to get the host, public key and short id from `GET /v1/info` on the agent. Compare them with the values on the page.

   The agent does not report a fingerprint. The fingerprint is the SHA-256 of node-control over the canonical JSON of `name`, `host`, `port`, `sni`, `public_key` and `short_id`.

10. Press Approve.

    The API is `POST /enroll/ingresses/<name>/approve` with `{"fingerprint": "<shown fingerprint>", "node_id": <shown node id>}`. The app refuses the request (409) if the fingerprint does not match the parameters that the bridge publishes at that moment. It also refuses (409) a node id other than the node that publishes them. `POST /enroll/ingresses/<name>/unapprove` removes the approval. Both POSTs need `Content-Type: application/json`.

11. Monitor the sync state on the row. The approval pushes the credential set immediately.

Phones get the new bridge when they refresh their subscription. For a profile imported by a one-time link, the person must refresh it.

- `GET /enroll/ingresses` returns one row for each bridge. The row has these fields: `name`, `host`, `source`, `approval`, `active`, `approved`, `fingerprint`, `node_id`, `address`, `hostname`, `given_name`, `online`, `sync`, `detail`, `aliases`, `node`, `intermittent`. It also has the key, short id and machine key prefixes. For a discovered bridge that has an approval, it also returns what that approval pinned: `approved_fingerprint`, `approved_node_id` and `approved_machine_key_prefix`. The review page (`/enroll/approve`) compares these with the values that the bridge publishes now. Thus a `changed` bridge shows exactly what is different before you approve it again. The store keeps only these three values, so the page cannot compare anything else.
- A `changed` bridge (its parameters are different, or another node id publishes them) is frozen. It is not in profiles and gets no sync. It keeps its old credential set until you approve it again or remove its approval. A revocation does not reach it during that time.
- Names in headscale are NOT proof of who owns a node. The given name starts as the hostname that the machine reports. Headscale derives it again when that hostname changes, while the given name still follows it. The given name follows it when it equals the hostname, or the hostname plus `-<digits>`. Only a name set with `headscale nodes rename <id> <name>` to a value that the hostname does not produce stays fixed. Thus:
  - **Set an explicit `agent_url` (the tailnet IP of the node, for example `http://100.64.0.12:9000`) on every configured bridge.** This removes the headscale lookup completely: the token goes only to that address, and no machine can change that address. (`AGENT_URL` does the same for the first entry.) The name lookup is only the fallback, and it is the weaker setting.
  - A CONFIGURED bridge without `agent_url` has this limit: the lookup accepts a tagged node only when its given name does not follow its hostname. Headscale gives the rule: the given name equals what headscale derives from the hostname, optionally with `-<number>` after it. The lookup also refuses hostnames that sanitise to nothing. Run `headscale nodes rename <id> <name>` on the bridge node first (the log says so when the app refuses a lookup). When several nodes share the name, the lookup fails and the app sends nothing to any of them.
  - The app identifies a DISCOVERED bridge by the node id AND the machine key of its approval, not by its name. The app finds the agent by that pair, and never sends its token or credentials to another node. The id alone is not sufficient, because ids can repeat after you rebuild or restore a headscale database. A node cannot choose its machine key. If the node list does not report machine keys, you cannot approve a bridge. Approvals made before the app pinned machine keys show `changed` ("approve again") until you approve them one more time. If that node goes away, the row becomes `invalid` ("the approved node is not present") and the app contacts nothing until you remove the approval. You can then review and approve a different node that now has the name.
> **WARNING:** Do not set the variable `AGENT_TOKEN_<NAME>` before you expect the node. Before approval, the app already sends this token (as the bearer of `GET /v1/info`) to a tagged node whose given name matches it. A pin of the node id after approval decreases this exposure but cannot remove it. Anyone who can register a tagged node with that name (and, for a host with no rename, a hostname that matches) receives that one token.

- A create, revoke, extend or approval answers after at most 3 seconds. If an agent did not answer by then, its row reads `pending` with state `unknown` until the push ends. The app already recorded the change itself, and that change never fails.

### Compromised bridge

Threat model, in short: a root attacker on one bridge host:

- Sees client source addresses and traffic for each credential.
- Sees its own Reality private key and the credentials that node-control pushes to it.
- Controls its own xray and agent (a revocation does not bind it).
- Sees every one-time link token and subscription secret that goes through it. The reason is that TLS ends on the front of the bridge, and plain HTTP then goes over the tailnet to node-control.

The attacker cannot reach the admin port of node-control or the agents of the other bridges, and cannot reach the tailnet through xray. Restrict both in the tailnet ACL: allow the agent port only from node-control, and `:8081` only from the bridge hosts.

What the design limits:

- Credentials are per bridge (`derived`), so credentials stolen from the agent or xray of a bridge are valid on that bridge only. This is true for a bridge that never served `link_host`.
- A bridge whose front serves `link_host` terminates TLS for profiles and subscription secrets. It sees complete profiles, with the credentials of every bridge (also the `base` credentials). Any host with the tag `tag:ingress` can fetch `:8081/sub/` with a secret that it collected.
- If such a bridge is compromised, do these steps:
  1. Rotate the subscription secrets and `ENROLL_SECRET_KEY` (this also changes every derived credential).
  2. Enrol again the devices that held `base` credentials.
- The `base` bridge holds the stored credentials. Keep it the bridge that you trust most, or migrate it to a derived entry in time.
- The app never uses a discovered bridge before approval, and the approval pins the fingerprint and the node id. A changed host stays frozen out of profiles and sync until you approve it again.
- The app asks each bridge with its own token and pushes to it only its own credential set. See the condition above for a bridge that serves `link_host`.

What it does not limit: a compromised bridge that serves `link_host` can give phones a modified profile (clients do not verify a signature). It can also read the tokens and secrets that go through it. The canary only detects this.

Detection: `scripts/profile-canary.sh <tailnet-base-url> <link-host> [<canary-sub-secret> | -]` fetches the profile of a dedicated canary device in two ways: directly (`<tailnet-base-url>:8081/sub/<secret>`) and through `https://<link-host>/sub/<secret>`. It compares the SHA-256 of the two bodies. It prints the two short hashes and `OK` or `MISMATCH`, never the body or the secret.

Exit codes: 0 identical, 1 different, 2 usage or fetch error. Each side must answer exactly 200 with a non-empty body. A redirect or an empty answer is an error.

To use the canary, do these steps:

1. Create a device only for the canary. The secret is the `<digits>.<token>` of the canary device.
2. Run the script from cron or CI on a machine on the tailnet.

> **WARNING:** Give the secret as the environment variable `CANARY_SECRET` or as `-` (one line on stdin). An argument shows in `ps`, and `sh -x` would print it.

A false `MISMATCH` is possible if the approved set of bridges changes between the two fetches. Run the script one more time before you act. It needs `curl` and `sha256sum` or `shasum`. `make test-node-control-scripts` tests it against local fakes.

The script only catches a bridge that serves the canary a different profile than all other clients. These bridges pass the check:

- A bridge that targets other phones.
- A bridge that only watches.
- A bridge that recognises the canary by its fixed `User-Agent` (`profile-canary`) or its source address and serves it the honest profile.

Structural fixes (not built), so that no bridge terminates TLS:

- Serve `link_host` from a host that is not on the data path of any bridge.
- Pass TLS through the front to a certificate on the side of node-control.

If a bridge is compromised, follow the incident runbook of the site (`ingress-compromise`). The runbook is in the private site repository that runs this deployment. It tells you to cut the host off, rebuild it, rotate what it held and enrol the affected devices again.

### What the bridge host sees

The one-time link (`/e/<token>`), its redirect and the subscription (`/sub/<secret>`) all go through the Caddy front of the bridge host. None of them carries the device name or owner: the deep link of the redirect uses the neutral `profile_name` as the profile label.

### Link previews

Messengers fetch a pasted link to build a preview. This would use a single-use link before the person taps it. `/e/<token>` and `/sub/<secret>` can answer a plain empty `404`, which does not consume the token. They do this when the User-Agent contains one of these values, without regard to case:

- `facebookexternalhit`
- `twitterbot`
- `telegrambot`
- `whatsapp`
- `slackbot`
- `discordbot`
- `skypeuripreview`
- `linkedinbot`
- `embedly`
- `bot`
- `crawler`
- `spider`
- `preview`
- `linkexpanding`
- `google-`
- `vkshare`
- `viber`

iMessage previews identify as `facebookexternalhit`/`Twitterbot`. Browsers (Safari, Chrome) and the client apps pass. An empty User-Agent, or no User-Agent, counts as a normal client. A preview bot with a User-Agent that is not in the list can still burn a link: create another link.

### Phone profile

The profile is a sing-box config:

- tun (`172.19.0.1/30`, `fdfe:dcba:9876::1/126`, auto/strict route).
- A selector `select` over the `auto`/`direct`/`exit` VLESS+Reality outbounds.
- DNS hijacked on the tun and resolved by `tls://1.1.1.1` through the selected outbound (`detour: select`, sing-box legacy DNS format, valid through 1.13).

The bridge hostname (the `server` of the VLESS outbounds) is the exception. A DNS rule `outbound: any` resolves it with the local resolver of the phone (`local` server, no detour). A lookup through `select` would need the outbound that needs the lookup. All other lookups go through the selected outbound.

Only the phone test verifies that this works and that only the bridge hostname reaches the local resolver. In `exit` mode, a site that the network of the client cannot reach must open. A DNS leak test must show only the resolver of the exit.

Differences from the Python app that this replaced:

- The app dials the agent through the embedded tailnet node.
- The app closes the database only after both listeners drain on shutdown.
- A misconfigured enrolment stops startup with a message that names the problem, never a secret. Examples are a variable that is not set, or an `ENROLL_CONFIG` that is not readable or not valid.

### Client apps and profile formats

node-control makes profiles and import links for the apps of a fixed catalog (#241):

| `id` | App | Profile format | Platforms | App Store id | Android package |
|---|---|---|---|---|---|
| `sing-box` | sing-box (iOS: "sing-box MT") | `sing-box` | `ios`, `macos`, `android` | `6785326793` | `io.nekohasekai.sfa` (on Google Play) |
| `karing` | Karing | `sing-box` | `ios`, `macos`, `android`, `windows`, `linux` | `6472431552` | `com.nebula.karing` |
| `clash` | Clash Mi | `clash` | `ios`, `macos`, `android`, `windows` | `6744321968` | `com.nebula.clashmi` |
| `shadowrocket` | Shadowrocket | `uri` | `ios`, `macos` | `932747118` | |
| `stash` | Stash | `stash` | `ios`, `macos` | `1596063349` | |
| `happ` | Happ | `uri`, or `uri-xhttp` with `"xhttp": true` | `ios`, `macos`, `android`, `windows`, `linux` | `6504287215` | `com.happproxy` (on Google Play) |
| `throne` | Throne | `uri` | `android`, `windows`, `macos`, `linux` | | `com.nb4a.throne` |

- The `id` is also the `client` value of a device that an operator makes.
- The App Store id is for the app page on iPhone (#271) and for the default iOS store link. The sing-box documentation links the iOS app "sing-box MT". For Happ it is the global listing.
- The Android package is for the app check on Android (#271). Only sing-box and Happ are on Google Play. Thus only they have a default Android store link.
- The one-time link of a `karing`, `clash`, `shadowrocket`, `stash`, `happ` or `throne` device opens a page with a button. These apps open only from a tap. The one-time link of a `sing-box` device redirects at once.
- `https://<link_host>/sub/<secret>` serves the format of the device's `client`. This did not change.
- `https://<link_host>/sub/<secret>/<format>` serves the profile in one format, for every device. Each import link of the app picker uses this form. Thus one device can go into each app, also into more than one app.

The formats are:

| Format | Content |
|---|---|
| `sing-box` | The sing-box JSON profile ("Phone profile"). |
| `clash` | The Clash (mihomo) profile, as JSON, which is also valid YAML. |
| `stash` | The Clash profile with the field names of Stash: `sni` for the VLESS server name and `auth` for the Hysteria 2 password. |
| `uri` | A base64 list of share links, one line for each link: a `vless://` link for each mode and bridge, and a `hysteria2://` link for each mode on a bridge with `hy2_port`. A link list has no groups, so the app shows each link and the person selects one. The name of each link is its tag, for example `auto-ingress-1-hy2`, never the device name. |
| `uri-xhttp` | The `uri` list, and after it one `vless://` link for each mode of each bridge with `xhttp`, for example `auto-ingress-1-xhttp`. Without such a bridge it is the same as `uri`. |

The `clients` key of `enroll.json` selects the apps of the app picker and gives a store link for each platform:

```json
"clients": [
  {"id": "karing", "install": {"ios": "https://apps.example.com/karing", "android": "https://store.example.com/karing"}},
  {"id": "shadowrocket", "install": {"ios": "https://apps.example.com/shadowrocket"}},
  {"id": "clash"},
  {"id": "happ", "install": {"ios": "https://apps.example.com/happ", "android": "https://store.example.com/happ"}}
]
```

Happ (#278) is an xray-core app. Its import link is `happ://add/<subscription URL>`, with the URL as it is (not
encoded).

Happ reads both kinds of link of the `uri` format: VLESS Reality with `flow=xtls-rprx-vision`, and Hysteria 2
with `obfs=salamander`. The Hysteria 2 links need an xray-core with the Hysteria 2 outbound and the Salamander mask
(`finalmask`). The bridges use the same core (26.10 or later). On an older Happ, only the VLESS links work. Happ names
the subscription after the link host, because its link has no name.

Happ can also get the XHTTP links of the bridges (#559). This is off by default. To turn it on:

1. Update `enroll-paths.caddy` on each front that serves `link_host`, and create its Caddy container again
   (`docker compose up -d --force-recreate edge`). With the old file, the import link of the app picker gets a 404.
2. Set `"xhttp": true` in the `happ` entry of `clients`, and restart node-control. Happ then gets the `uri-xhttp`
   format. If `enroll.json` has no `clients` key, add the key. List all the apps that you offer, because the picker
   shows only the apps of the list.
3. Tell each person to update Happ. The links need VLESS Encryption and XHTTP uploads by GET in a header.
4. Tell each person who added Happ from the app picker to add the subscription again. The plain URL `/sub/<secret>` of a
   `happ` device changes by itself at the next update of the subscription.

The XHTTP links go through the HTTP edge. They are at the end of the list. Happ does not change to them by itself: when
the direct links do not work, the person selects a link with the name `<mode>-<bridge>-xhttp`.

Throne (#295) is a sing-box client for Windows, macOS, Linux and Android. It has no iOS app, so the picker does not
show it on an iPhone. Its import link is `throne://addsub/<Base64>`: the standard Base64 of
`<subscription URL>#<profile_name>`. Throne asks before it adds the subscription.

- Throne for Android is on GitHub only, not on Google Play. Give its download link in `install.android`. Without it,
  the Android app check sends a person without Throne back to the picker with a "not installed" note.
- On macOS, the Throne download has no Apple developer signature. The person must allow it in the system settings
  before it opens.
- On Windows and Linux, the installer and the `.deb` and `.rpm` packages register `throne://`. A ZIP copy does not.
  Its user must turn on **Register throne:// links at startup** in its settings, or copy the subscription URL and
  paste it into Throne.

- `id` is required. It must be an `id` of the catalog, and each `id` can occur one time only.
- `install` is optional. Its keys are platforms (`ios`, `android`, `macos`, `windows`, `linux`). Its values are `https` URLs of the store page of the app, 500 characters or fewer. Without an `ios` link, the iOS link is `https://apps.apple.com/app/id<App Store id>`.
- `app_store_id` is optional: a string of 1 to 12 digits. It replaces the App Store id of the catalog, for example when an app gets a new listing.
- `android_package` is optional: an Android application id, for example `com.example.app`. It replaces the Android package of the catalog. A replaced package gets no default Google Play link. Give its store link in `install`.
- `xhttp` is optional: `true` or `false`. The default is `false`. Only `happ` can have `true`. See the Happ part above.
- An empty list is an error. To show all apps, remove the key.
- Which apps your people can get depends on the app stores that they can use. Keep the list and the store links in your private repo.

## The Devices page tree

The Devices page (#287) shows one tree. Each row of the first level is one of these:

- A person who enrolled themselves through the identity provider. The row shows the email, the state, and the last sign-in. It has **Lock** or **Unlock**, and **Invite device**.
- An owner that an operator typed when they enrolled a device. The row has no lock: the owner is only a label.
- "Invited, not signed in yet": the waiting invitations for emails that have no person and no owner yet.

Each person has one row (#440):

- An owner that an operator typed can be the email of a person (the letter case can be different). Then its devices
  are in the row of that person. Each of these devices shows "enrolled by an admin", because **Lock** does not revoke it.
- A waiting invitation for the email of an owner that an operator typed is in the row of that owner.

Open a row to see its devices and its invitations. A device row has the actions as before (**New link**, **Extend**, **Revoke**, **Delete**). An invitation row shows its state and its end date, with **Withdraw** while it waits. The hover text of an invitation shows who made it.

- The table has no **Owner** column (#440). The row of the person or the owner gives the owner. The hover text of
  the device name shows the stored owner.
- The **Expires** column shows the days to the expiry, for example "in 84 days", "today" or "3 days ago". The hover
  text shows the date.
- Two or more devices in one row can have the same name (the letter case is not important). Then each of them
  shows the count, for example "2 with this name". Rename or revoke the device that is not in use.

- The row of a person or an owner shows its counts (#439), for example `2 devices · 1 connected today · 1 not set up`.
  The counts include all the devices of the row that are not revoked, with all filters. They also show how many
  devices need help, expire soon or are expired, and the waiting invitations. "Connected today" means traffic in the
  last 24 hours.
- When no device of the row connected today, the row shows **last connected**: the newest traffic of its devices. The
  last sign-in to the self-service page is in the hover text only, because it is not a connection.
- Use the filters to find devices that have a problem (#439). The filters apply to the devices:

  | Filter | Devices that it shows |
  |---|---|
  | **Needs help** (default) | Devices that are set up but have no traffic yet. Also devices that had traffic, but not in the last 7 days. A revoked device is not included. |
  | **Active** | All devices that are not revoked (#440). |
  | **Expiring soon** | Devices that expire in 7 days or less. |
  | **Not set up** | Devices that are not expired and that no app has the profile of. |
  | **Revoked** | Revoked devices. |
  | **All** | All devices, also revoked devices, and all invitations. |

- A waiting invitation shows under **Active** and **All**. A used, expired or withdrawn invitation shows only under
  **All**. The other filters show no invitations.
- A link with an unknown filter opens **Needs help**.
- A device row that had no traffic for more than 7 days shows `No traffic for N days`.
- The table has no **Client** column (#436). For a device made on the self-service page, the stored client is
  always `sing-box`: the person picks the app later.
- The search box finds people, the email of a person, owners, device names and invitation emails, and opens the rows
  that it finds. To examine the devices of one person, use **All** and type the email of the person.
- The open rows are in the URL (`?open=`). A reload and the refresh keep them.
- Without self-enrolment, the tree has only the owners and their devices.

## Console shell

One shell wraps every admin page. The shell has these parts:

- A sidebar of the pages that are available in this deployment.
- A top bar with a search button, the top-bar actions and a freshness note.
- A strip for changes that run against a deadline.

The app adds the shell to the HTML responses of the admin listener, inside the Host guard. It never adds the shell to the public listener, to JSON, to non-200 responses or to any request other than GET and HEAD. The app serves the shell files (`hl.css`, `hl.js`, `shell.js`, `palette.js`, `theme.js`, the fonts) under `/_ui/` and loads nothing from another origin.

With fewer than two visible entries, the shell is compact: a header with the theme control and no sidebar. On a phone, the sidebar becomes a menu, and the theme control (System, Light, Dark) is inside it.

`/` is Overview: what needs the operator now and the health of each system. The node list moved to `/nodes`. `/` shows Overview only when at least two other pages exist. With fewer, `/` goes directly to the one page. Activity is `/activity`. The sidebar lists the enrolment page as Devices (`/enroll`).

`GET /_nav.json` returns the entries that the caller can see, as `[{"label","path","order","group","icon"},...]` with `Cache-Control: no-store`.

### Sidebar entries: `Navigator`, `NavItem`, `Allow`

A module with an admin page adds entries when it implements `core.Navigator`. The core collects them after every module registered. Thus a module that is switched off (return `nil`) or that failed to register never shows:

```go
func (m *Module) Nav() []core.NavItem {
	return []core.NavItem{{Label: "Reports", Path: "/reports", Order: 30, Group: "operate", Icon: "tasks",
		Source: "reports", Allow: admins.Has}}
}
```

| `NavItem` field | meaning |
|---|---|
| `Label` | 1 to 24 printable characters (no control, bidi or zero-width characters). |
| `Path` | A local absolute path (`/x`, not `//x`, `http://x`, `javascript:x`; no `?`, `#`, colon, space, quotes or angle brackets). |
| `Order` | From low to high. The label decides a tie. |
| `Group` | `""` (top, ungrouped), `operate` or `configure`. |
| `Icon` | A name from `internal/ui/icons.go` (16 px line icon), or empty. |
| `Allow` | `func(login string) bool`. nil means anyone who can reach the listener. The app filters entries for each caller, in the sidebar and in `/_nav.json`. A caller that the app cannot identify (or a tagged node) sees only entries without `Allow`. |
| `Source` | The attention source (usually the module name) whose item count shows next to the entry. Empty means no count. |

The longest path that matches is the current page. Entries that are not valid and duplicate paths stop the start with an error that names the module.

> **WARNING:** Do not use `Allow` as access control. `Allow` only decides what the page shows. The routes of the module must still check the caller.

### Top-bar actions: `ActionProvider`

A module implements `core.ActionProvider` (`Actions() []core.NavAction`, each `{Label, Path, Icon}`) to add a button to the top bar, such as "Enrol device" (`/enroll?enrol=1`). An inactive module returns none. The actions also show in the command palette.

### Attention: `AttentionSource`

`core.AttentionSource` is `Attention(ctx, login) ([]AttentionItem, []SystemLine, error)`. Items are things that need the operator. A system line is the one-line health of the module (`ok`, `waiting`, `critical`, `unknown`, `off`). Levels are `timed` (has a `Deadline`), `critical`, `waiting` and `info`, most urgent first. The console uses hue for attention only: amber for waiting, red for at risk.

`GET /_attention.json` merges all sources, sorts by level and then age, and returns `{"items","systems","hidden_systems","updated_at"}`. The core scrubs and limits all text, and action paths must be local. Do not put a secret in an item.

The core leaves out a source that returns `core.ErrNotVisible` for this caller, and sets `hidden_systems`. A source that fails or does not answer in time becomes a critical "could not be checked" item, never its error text. Overview, the sidebar counts and the timed strip all read this one endpoint.

### Acknowledge an attention item

A person who looked at an item can acknowledge it: "I know, stop asking". The item goes from the queue, the sidebar counts and the lamp, and no longer blocks "All clear". It stays in a collapsed "Acknowledged (N)" section on Overview with an Undo. It stays in `/_attention.json` with `acknowledged: {by, at, until}`. The system line follows the items that are left, and adds "N acknowledged" to its summary.

> **WARNING:** Do not acknowledge an item to correct a problem. **An acknowledgement fixes nothing and changes no behaviour.** A bridge that is out of sync stays out of sync, and revocations stay not in effect there. The page only no longer points at it, for everyone who can see the item (acknowledgements are shared, not per person). The Nodes page still shows the state of the row.

An acknowledgement ends by itself, and the item goes back in the queue, when one of these occurs:

- The item changes meaning: another level or another reason. `AttentionItem.AckKey` holds the meaning, which a source sets. The default is the id and the level. A bridge that goes from `unreachable` to `rejected` comes back. A change of a count or an age in a title does not bring it back.
- Its optional expiry passes (the page offers until it changes, 1 day and 7 days).
- The item clears: its source answered, without it. A source that sent an error or is hidden from the caller never ends an acknowledgement. A module with a system line that reads `unknown` also never ends one, because it could not fully look. The app notices a clear only while a console is open. An item that clears and returns while nobody looks keeps its acknowledgement, if it has the same meaning.

Permissions:

- Only a person who sees the item in their own attention list at that time can acknowledge it or undo that.
- You cannot acknowledge `timed` items, because they count down to something.
- You cannot acknowledge the "could not be checked" item of a source that does not answer, because nothing can be known about it.
- `POST /_attention/acknowledge` takes `{"id", "ack_token", "expires_in_seconds"}`. The expiry is up to 90 days. If it is absent, the acknowledgement stays until the item changes.
- `POST /_attention/unacknowledge` takes `{"id", "ack_token"}`.
- These routes are for a named person only, never a tagged node, and only with `Content-Type: application/json`.
- `ack_token` is what the item said it was when the caller saw it. The app refuses a request with an older token (409), so nobody acknowledges a change that they did not see.
- An item offers a token only when you can acknowledge it.

Activity records each acknowledgement and undo, with the actor, the time and the title of the item. Activity does not record an acknowledgement that ends by itself. The app shows those entries only to a person who can see the module that reported the item. It asks the module in the same way as the attention list does, so a module that hides itself from a caller hides them too.

**Off without an enrolment store.** Acknowledgements are in the enrolment backend, next to the audit log: the `attention_acks` table in SQLite or the hash `<prefix>:acks` in Redis. With neither (`ENROLL_DB` and `ENROLL_REDIS` not set), the app has no location to keep them, so no item offers an acknowledgement and no button shows.

While the app cannot read the store, it shows every item as not acknowledged, and you cannot acknowledge anything. Acknowledgements are not part of `enroll-export`, `enroll-import` or the backup script. After a restore, every item is back in the queue.

### Activity: `ActivitySource`, `ActivityGate`

`core.ActivitySource` is `Activity(ctx, login, limit) ([]ActivityEntry, error)`. An entry is `{at, actor, source, action, detail}`. `GET /_activity.json?limit=N&source=NAME` merges the sources, newest first. The core sets the default and maximum limits. `partial` is true when a source failed. The Activity page at `/activity` and the recent-activity panel on Overview show it, with sentences from the one shared `activity-text.js`.

A source can also implement `core.ActivityGate` (`HasActivity() bool`). This tells, without a request for entries, if the source keeps a log at all (it is active and has a location to read from). The Activity page and its sidebar entry exist only when a source has a log. A source without the method counts as a source with a log. For example, without the enrolment backend, the app keeps node actions nowhere that it can read back, so the nodes module reports none.

Recorded actions come from these sources:

- The enrolment audit log (device and bridge actions, node start and stop).
- The policy `outcomes` table.
- The funnel audit log.
- The task run history.

### Search: `SearchSource`

`core.SearchSource` is `Search(ctx, login) ([]SearchItem, error)`. An item is `{label, kind, path}` (a device name, a node id, a task id, a namespace). `GET /_search.json` merges them. A source that fails or is hidden gives nothing. The app drops items with an empty label or a non-local path.

The command palette (`Ctrl/Cmd+K`, or the search button) filters these in the browser: the pages from `/_nav.json`, the top-bar actions and these items. A secret is never a search item.

### The enrolment audit log

With enrolment on, the app records device and node actions as `core.AuditEntry` (`at`, `actor`, `action`, `detail`) in the enrolment backend. The actions are `device.create`, `device.link`, `device.revoke`, `device.delete`, `device.extend`, `device.rotate_secret`, `bridge.approve`, `bridge.unapprove`, `bridge.push`, `selection.preview`, `selection.apply`, `selection.revert`, and node start and stop. The backend location is the `audit` table in SQLite, or the list `<prefix>:audit` in Redis.

The log has a limit of **1000** entries, newest first. The app drops older entries when it writes new ones. It also records acknowledgements here (`attention.acknowledge`, `attention.unacknowledge`). The detail holds names and dates only, never a link, key or subscription URL. The app cuts each field to a fixed length. A failure to write an entry goes to the log and never fails the action.

> **CAUTION:** Do not expect a restore to give back the audit log. The log is not part of `enroll-export`, `enroll-import` or the backup script. **A restore of a backup does not bring the audit log back**, and a restored database starts with an empty log.

### Policy outcomes

The policy console records how each applied change ended, in the `outcomes` table of its SQLite database. The values are `confirmed`, `reverted` (by the watcher at the deadline) or `reverted_on_request` (by an operator before the deadline). The record has the actor (`system` for the automatic revert) and the time. It holds no policy text. Activity and Overview read it. A change that ended before the table existed has no record, and shows without an actor or time.

### Demo

`make demo SCENARIO=attention|clear|partial|minimal` (from this directory) runs `cmd/console-demo`. This is the whole console on `127.0.0.1:8099`, with invented data and local fakes for headscale, the enrolment agent, the task runner, a provider and Redis. It listens on loopback only, refuses other addresses and is not part of the image.

- `attention` seeds one of every kind of problem and one acknowledged item. `bridge-4` is on machine `vm-4`, marked intermittent and unreachable.
- `clear` seeds none.
- `partial` is `clear` as a caller sees it who is in none of the `*_ADMIN_USERS` lists. The policy, tasks and funnel entries and systems are hidden.
- `minimal` switches on the nodes module only, so the console is the compact one.

## Self-enrolment with OIDC (optional)

With self-enrolment, people of your organisation add their own devices after they sign in with your identity provider (#102). One enrolment gives two ways in:

- a relay device, the same as a device that an operator enrols, with the owner `oidc:<subject>`;
- a one-time headscale pre-auth key for a regular tailnet client, for a headscale user of that person only.

Set `OIDC_ISSUER` to turn it on. It needs:

- the enrolment store (`ENROLL_DB` or `ENROLL_REDIS=1`) and the headscale API;
- **at least one bridge in `ENROLL_CONFIG`** (#219). Without one, node-control stops at start with
  `ENROLL_CONFIG: at least one bridge is required`. So a site with only a control host and exit nodes cannot use `/me`
  until it runs a bridge (an ingress relay). The relay device of each enrolment needs it.

### Environment

| Variable | Meaning |
|---|---|
| `OIDC_ISSUER` | The issuer URL, exactly as in the `iss` claim. The app reads `/.well-known/openid-configuration` at start. |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | The client at the identity provider. The secret is optional for a public client. The app always uses PKCE. |
| `OIDC_REDIRECT_URL` | `https://<link_host>/oidc/callback`. It must be on the `link_host` of `enroll.json`. Register it at the identity provider. |
| `OIDC_DB` | The path of a small SQLite file for people and sessions, for example `/var/lib/tailscale/oidc.db`. Keep it on persistent storage. |
| `OIDC_ALLOWED_GROUPS` | Comma-separated values of the groups claim that may enrol. Empty: every person who can sign in. |
| `OIDC_GROUPS_CLAIM` | The claim with the groups. The default is `groups`. |
| `OIDC_SCOPES` | The scopes, separated by spaces. The default is `openid profile email`. Add `offline_access` if your identity provider needs it for a refresh token. |
| `OIDC_MAX_DEVICES` | The active devices per person, 1 to 100. The default is 3. |
| `OIDC_DEVICE_DAYS` | The lifetime of a relay device, 1 to 3650 days. The default is 90. |
| `OIDC_KEY_MINUTES` | The lifetime of the tailnet key, 5 to 1440 minutes. The default is 60. |
| `OIDC_RECHECK_MINUTES` | How often each person is checked again at the identity provider, 5 to 1440 minutes. The default is 60. |
| `OIDC_SESSION_MINUTES` | The browser session, 5 to 1440 minutes. The default is 480. |
| `OIDC_EXTEND_WINDOW_DAYS` | Self-extend (#301): a person can extend their own device on `/me` in the last N days before it expires, 0 to 365. The default is 0: off. |
| `OIDC_EXTEND_GRACE_DAYS` | Self-extend: also up to N days after the expiry, 0 to 365. The default is 0. |
| `OIDC_GROUP_GRANT_HOURS` | Group grants (#461): the tailnet grants to `group:<name>` match the stored groups of the owner while they are at most N hours old, 0 to 720. N must be more than `OIDC_RECHECK_MINUTES`. The default is 0: off, and group grants give no access. See "Group grants". |
| `OIDC_INVITE_ONLY` | `true` or `false`. The default is `false`. With `true`, a person can add a device only with an invitation: `/me` has no "Add a device" form, and node-control refuses the form with 403. With `false`, the form stays, as before. Invitations work with both values. |
| `OIDC_INVITE_REQUIRE_VERIFIED` | `true` or `false`. The default is `true`: an invitation makes a device only when the ID token has `email_verified` set to `true`. Set `false` only when your identity provider does not send the claim and people cannot change the email of their account. See "Invitations". |
| `ENROLL_CLIENT_ICON_DIR` | Optional. A directory with the app icons of the app picker: `<id>.svg`, `<id>.png` or `<id>.webp` for each `id` of the catalog, 64 KiB or less for each file. node-control reads the files at start and ignores other files. Without an icon, the button shows the first letter of the app. This repository has no app icons, because they are the marks of their makers. Keep the icons in your private repo and lay them over the app. |

### How a person enrols

1. The person opens `https://<link_host>/me` and selects **Sign in**.
2. The identity provider signs the person in and sends the browser back to `/oidc/callback`.
3. The person names the device and selects **Add device**.
4. The app picker opens (see "App picker"). It shows the tailnet key one time only. A reload does not show the key again.
5. The person selects the button of the installed app. The app opens and adds the profile.

The page lists the person's devices. For each active device, **Add to an app** opens the app picker again. The person can revoke an own device. The front of the link host must proxy `/me`, `/me/*`, `/oidc/*` and `/i/*` to `:8081` of node-control, as it does for `/e/` and `/sub/`. A bridge front with another name can serve these pages too: `/me`, `/oidc/login` and `/i/<token>` send the browser to `link_host`, where the sign-in runs (#270). The redirect URL at the identity provider and the cookies of the sign-in are on `link_host` only.

### Last active

The device table on `/me` has a "Last active" column (#450). It shows the later of two stored times: the last time the traffic counters of the device grew, and the last download of its profile. It is a relative time ("3 hours ago"), with the exact UTC time on hover. "Never" means neither happened. An ended device shows its last value too.

`/me` reads only the stored values and does not ask the bridges. Thus the value can be up to one activity check old, about 5 minutes. A person sees the times of their own devices only.

### Extend a device

With `OIDC_EXTEND_WINDOW_DAYS` set, a person can extend an own device on `/me` (#301). The **Extend** button shows in
the last `OIDC_EXTEND_WINDOW_DAYS` days before the expiry, and up to `OIDC_EXTEND_GRACE_DAYS` days after it. It never
shows for a revoked device.

- The new expiry is the time of the extend plus `OIDC_DEVICE_DAYS`. It is not added to the old expiry.
- The device keeps its id, UUIDs and subscription URL. The app keeps working after its next profile update. The
  person does not import a new profile.
- node-control asks the identity provider about the person first, as the re-check does. A person that is no longer in
  `OIDC_ALLOWED_GROUPS`, or that the identity provider refuses, gets 403 and is locked. If node-control cannot reach
  the identity provider, the extend gets 503 and nobody is locked.
- Outside the window, the request gets 409.
- The Activity page shows `device.self_extend` with the device name and the new expiry.

The front of the link host must also proxy `/me/devices/<id>/extend`. The shared `enroll-paths.caddy` allows it.

### The headscale user of a person

One person is one headscale user (#253). On the first device, node-control looks for a headscale user of the person, in this order:

1. The user that the OIDC login of headscale made for the same issuer and subject. Its provider ID is `<OIDC_ISSUER>/<subject>`. This needs the same issuer in `OIDC_ISSUER` and in `oidc.issuer` of headscale.
2. The user `oidc-<hash>` that an earlier attempt of node-control made.
3. The one user with the person's email. node-control uses it only when the ID token has `email_verified: true`.
4. If there is none, node-control makes the user `oidc-<hash>`, with the person's email.

If more than one headscale user has the email, node-control does not make the device. Remove or rename the extra users, then let the person try again.

A person who enrolled before 0.15.2 keeps the user that node-control recorded. To merge such a person, move the nodes and delete the extra user in headscale.

node-control uses the recorded user only while it is still in headscale (#288). If you delete it, the next device of the person does the lookup above again and records the result. The log then has `step=headscale_user cause=user_not_found`. Before 0.16.1, the person got "Something went wrong" until you set `hs_user_id` to `0` in `OIDC_DB` by hand.

A failed self-enrolment writes the step and a safe cause to the log, for example `step=pre_auth_key cause=create_failed`. It never writes text from headscale.

### App picker

`/me/devices/{id}` shows one button for each app of `clients` in `enroll.json` (all apps of the catalog without the key). It shows the page only for an active device of the signed-in person.

- The page finds the platform from the User-Agent of the browser and shows only the apps for that platform. **Show all apps** shows all of them. An iPad that asks for desktop pages shows as a Mac. Each app of the catalog for iOS also runs on a Mac.
- A web page cannot find which apps are installed. Thus each button has the store link of `install` for that platform, when `enroll.json` gives one.
- Each button is the import link of the app, with the subscription URL of the app's format (`/sub/<secret>/<format>`). On an iPhone, a button of an app with an App Store id opens the app page of that app (next section). Under the button, **Open without the check** is the import link itself.
- **Add the profile by hand** shows the subscription URL of each format.

> **CAUTION:** The app picker shows the subscription URLs each time the person opens it. Anyone with such a URL can use the device. The page is only for the signed-in owner of the device, and it is never cached.

### App page on iPhone

A web page cannot find which apps are installed. Safari can, for one app on each page, with the Smart App Banner (#271). `/me/devices/{id}/app/{app}` uses it:

- The page has `<meta name="apple-itunes-app" content="app-id=<App Store id>, app-argument=<import link>">`.
- In Safari, the bar at the top of the page shows **Open** when the app is installed, and **Get** or **View** when it is not. **Open** starts the app and gives it the import link.
- The page also has an **Open in &lt;app&gt;** button with the same import link, and a **Get &lt;app&gt;** link. Use them in other browsers, and when the bar is closed.
- The page is only for an active device of the signed-in person. The app must be one that the site offers, with an App Store id. Other requests get 404.

Only Safari on iPhone and iPad shows the bar. The in-app browser of a messenger does not. Thus send the invitation link, and tell people to open it in Safari. Safari on an iPad asks for desktop pages by default and shows as a Mac. Thus an iPad gets the import links of the Mac, without the app page.

> **CAUTION:** Make sure that each app opens the import link from **Open** before you tell people to use the bar. The device test of #243 includes this check. If an app does not open the link, people can use the button.

### App check on Android

On Android, each picker button of an app with an Android package is an `intent://` link (#271), for example:

```
intent://install-config?url=<subscription URL>&name=tunnel#Intent;scheme=karing;package=com.nebula.karing;S.browser_fallback_url=<fallback>;end
```

- If the app is installed, Chrome opens only that app, with the import link.
- If the app is not installed, Chrome opens the fallback. The fallback is the `android` link of `install`. Without one, it is the Google Play page of an app on Google Play. Else it is the picker again, with a note that the app is not installed.
- Chrome, Edge, Samsung Internet and Chrome Custom Tabs use these links. Most messengers open links in Chrome Custom Tabs.
- Under each button, **Open without the check** is the import link itself, for browsers that do not use `intent://` links.

No edge change is necessary: the links use the paths of the picker.

### Invitations

An invitation lets one person add one device. It is bound to one email address (#241).

To invite a person, do these steps:

1. On the Devices page, go to the **Invite a person** form. For a person who is already in the tree, select **Invite device** on their row: the form gets their email.
2. Type the email address of the person.
3. Optional: type the number of days that the invitation is valid, 1 to 90. The default is 7.
4. Select **Invite**. The form shows the link `https://<link_host>/i/<token>` one time only.
5. Send the link to the person.

The invitation shows in the tree: under the person, or under "Invited, not signed in yet" until the person signs in. **Withdraw** on its row cancels a waiting invitation.

Then this occurs:

- The person opens the link. node-control keeps the token in a cookie for 10 minutes and starts the sign-in.
- After the sign-in, node-control compares the email of the account with the email of the invitation. The comparison ignores upper and lower case.
- If they are the same, node-control spends the invitation and makes the device for the person. Then it shows the app picker with the tailnet key.

> **WARNING:** The invitation trusts the email that the identity provider gives. Keep `OIDC_INVITE_REQUIRE_VERIFIED` at `true` if people can set the email of their account at your identity provider. Otherwise a person can type the email of the invitation and get the device.

node-control makes no device in these cases:

- The invitation was used, withdrawn or has expired.
- The account has another email address.
- The ID token does not have `email_verified` set to `true`. With `OIDC_INVITE_REQUIRE_VERIFIED=false`, a token without the claim is also accepted, but `false` is always refused.
- The person is at the device limit (`OIDC_MAX_DEVICES`) or locked.
- The person is not in `OIDC_ALLOWED_GROUPS`.

In all cases but the first, the invitation stays usable. **Withdraw** stops an invitation that made no device, also during a sign-in that uses it. To stop a device that an invitation made, revoke the device. A withdrawal of such an invitation gets 409.

node-control keeps the invitations in `OIDC_DB`. It stores only the hash of the token. A link preview of a messenger gets an empty 404 and does not start the sign-in.

API:

- `GET /enroll/invites`: all invitations, newest first. Each has `id`, `email`, `device_name`, `created_by`, `created_at`, `expires_at`, `used_at`, `used_by`, `device_id`, `revoked` and `state` (`pending`, `used`, `expired` or `revoked`). It never shows a token.
- `POST /enroll/invites` with `{"email": "...", "device_name": "...", "days": 7}`. Only `email` is required. The answer has the `url` of the invitation. No other call shows it. It needs `admin` on `enroll`, because an invitation gives a relay device and a tailnet key.
- `POST /enroll/invites/{id}/revoke`: withdraws an invitation that made no device. It needs `operate` on `enroll`. For an invitation that made a device, the answer is 409.

### Locks

On the Devices page, each person who enrolled themselves is one row of the tree (see "The Devices page tree"). **Lock** on that row does these steps at once:

1. It refuses new sign-ins and ends the person's sessions.
2. It revokes all relay devices of the person and pushes the change to every bridge.
3. It expires every tailnet node of the person's headscale user and the unused keys of that user.

If a headscale step fails, the answer says so, and the relay devices are revoked anyway. Lock again to retry. **Unlock** lets the person sign in again. Revoked devices stay revoked, and expired nodes stay expired.

The app also checks each person again at the identity provider, every `OIDC_RECHECK_MINUTES`. It uses the person's refresh token. The app locks the person in these cases:

- The identity provider refuses the refresh token, for example because it disabled the person.
- The groups claim no longer has an allowed group.

If the identity provider does not answer, the app locks nobody. The person's row shows the failed check, and the app tries again. If the identity provider gives no refresh token, the app cannot do this check. Then only a lock in the console removes access.

API: `GET /enroll/people`, `POST /enroll/people/{subject}/lock` (body `{"reason": "..."}`, optional) and `POST /enroll/people/{subject}/unlock`. Lock and unlock need `enroll.admin`.

### Threat model

- The public pages are on the enrolment listener, behind the front of the link host. They set a strict Content-Security-Policy and run no script. Images come only from the same origin (the app icons).
- An app icon is served with `X-Content-Type-Options: nosniff` and a `sandbox` Content-Security-Policy, so a script in an SVG file does not run.
- The session cookie is `__Host-`, `Secure`, `HttpOnly` and `SameSite=Lax`. The app stores only the hash of the session id. Every form needs the CSRF token of the session.
- The app checks the signature of the ID token with the keys of the issuer. It also checks `iss`, `aud`, `azp` (with more than one audience), `exp`, `iat` and `nonce`. It does not accept the `none` algorithm. It reads the keys again at most once a minute for an unknown key id.
- The login state is single-use and expires after 10 minutes. The PKCE verifier stays on the server. The state is also in a `__Host-` cookie of the browser that started the sign-in. A callback in another browser gets 400, so a callback URL of another account cannot sign a browser in to that account.
- The app seals the refresh tokens with a key derived from `ENROLL_SECRET_KEY`. The `OIDC_DB` file alone gives no access.
- The tailnet key is single-use, not reusable and not ephemeral. It has no tags, so the node gets only the ACL of its own user.
- A person sees and revokes only their own devices.

## Policy console (optional)

Set `POLICY_DB` to serve `/policy` on the admin listener for the logins in `POLICY_ADMIN_USERS`. Use the console to edit the headscale policy, preview the diff, apply and confirm. An applied change reverts by itself after `POLICY_REVERT_SECONDS` unless you confirm it. This also covers a restart of this app during that time.

The console refuses every route (403) for other users and for tagged nodes. It never logs policy text. Headscale must run its policy in database mode.

`ENROLL_ALLOWED_HOSTS` is required with `POLICY_DB` and must not contain a bare `*` (a `*.example.com` suffix is permitted). The Host guard of the core protects the console from DNS rebinding.

Confirm names the pending change. It succeeds only while headscale still serves the policy of that change.

"Revert now" in the pending banner undoes the pending change immediately, without a wait for its deadline. The "Revert" buttons in the history restore an older policy as a new change, so they are disabled while a change is pending.

> **WARNING:** If the page shows a warning that the automatic revert continues to fail, check headscale. Then use Confirm or Revert now as the way out. Confirm keeps the change. Revert now tries the revert again.

The console adds a "Policy" entry to the sidebar. Its Content-Security-Policy (`ui.PageCSP`, like every admin page) allows scripts and styles only from the files of the page: no inline script and no style attributes.

### Policy map

The policy map shows the live policy as a graph: who can reach what. The idea comes from
[tailscale-network-topology-mapper](https://github.com/SimplyMinimal/tailscale-network-topology-mapper) by SimplyMinimal
(Apache-2.0). node-control copies no code from that project. The design is in ADR 0005
(`docs/adr/0005-policy-map-in-node-control.md`).

The map has a page, the "Map" tab of the console (#429), and an API (#428).

#### The Map tab

The Map tab is `/policy/map`. The "Editor" and "Map" links at the top of the console change between the two tabs.
The tab needs `policy.view`, the same as the console. It is read-only and available when the console is active
(`POLICY_DB`). It needs no other variable.

The tab shows the graph of `GET /policy/api/map`. Each selector is a node. Each path ("source can reach destination")
is an arrow. These are the functions of the tab:

| Function | How to use it |
|---|---|
| Pan, zoom and drag | Drag the background to pan. Use the mouse wheel or pinch to zoom. Drag a node to move it. |
| Layout | Select "Force (cose)" (the default) or "Who → what (breadthfirst)". The page keeps the choice in the URL (`?layout=breadthfirst`). |
| Search | Type a part of a name, a port or a protocol. The page highlights the nodes and paths that match and dims the other ones. |
| Neighbours | Click a node. The page highlights the node, its paths and the nodes at their other ends. Click an arrow to highlight the path and its two ends. Click the background to stop the highlight. |
| Tooltip | Put the pointer on a node or an arrow, or click it. A node shows its kind, members, owners, address, approvals and the number of paths. An arrow shows the access (protocol, ports, apps, SSH users), `via`, posture, and the rules with their line numbers (for example `acls[3], line 42`). |
| Filter by kind | Click a kind (group, tag, user, host and so on) to hide or show its nodes. A hidden node also hides its paths. |
| Fit | Click "Fit" to show the full graph. |
| Table | Click "Table" to show the same paths as rows: source, destination, access and rules. Click a column head to sort. The search filters the rows. |

The legend shows the colour of each kind. A dashed arrow is an SSH path. A node with a dashed border is a group, tag or
host that no rule uses.

The table view shows the same paths as the graph. Use it with a screen reader, because a screen reader cannot read the
graph. The page opens in the table view on a narrow screen (760 px or less).

If `truncated` is `true`, the page tells
you that the map is cut. Then filter by kind, or use the table. If the graph cannot start, the page shows the table.

The colours come from the tokens of `hl.css` (`--map-<kind>` in `static/map.css`). When the theme changes, the page
reads them again and sets the graph style again.

The graph library is the core of [Cytoscape.js](https://js.cytoscape.org/) 3.35.0 (MIT), with no extensions. The file
is `internal/policy/static/vendor/cytoscape.min.js`, with its `LICENSE`. The page loads it from node-control, not from
a CDN.

`make vulncheck` and Dependabot do not see this file. `make check-vendored` (part of `make lint`) compares its
version and SHA-256 with `static/vendor/VENDORED`. Thus a changed file fails CI. To update the library, do these steps:

1. Download the npm tarball of the new release (`npm pack cytoscape@<version>`).
2. Compare the tarball with the registry value (`npm view cytoscape@<version> dist.integrity`).
3. Copy `package/dist/cytoscape.min.js` and `package/LICENSE` into `static/vendor/`.
4. Write the new version and SHA-256 values in `static/vendor/VENDORED`.
5. Run `make check-vendored` and `make test-node-control`.

The page works under `ui.PageCSP`. Cytoscape.js usually adds an inline style element, which the CSP blocks. The
page prevents this: its style sheet `static/map.css` has the ID that Cytoscape.js looks for.

The test `TestMapPageRunsUnderPageCSP` loads the page in headless Chrome or Chromium and fails on a CSP violation. It needs a
browser (`HEADLAMP_CHROME`, or `google-chrome` or `chromium` on `PATH`). Without a browser, the test does not run.
With `HEADLAMP_BROWSER_TEST=require`, a missing browser fails the test.

#### The API

`GET /policy/api/map` returns the graph of the live policy. It needs `policy.view`, the same as the console. It changes
nothing. It is available when the console is active (`POLICY_DB`).

The graph has these parts:

| Field | Content |
|---|---|
| `nodes` | One node for each selector: `id`, `kind`, `label`, `rule_types` (`acls`, `grants`, `ssh`). A group also has `members`, a tag has `owners`, a host has `address`. `approves` shows what the node approves in `autoApprovers` (`exit node`, `route <prefix>`). `unused` is `true` for a group, tag or host that no rule, approver, tag owner or group member list uses. |
| `edges` | One edge for each source, destination and access: `from`, `to`, `proto`, `ports`, and as applicable `via`, `posture`, `apps`, `ssh_users`, `ssh_action`. `refs` gives the rules of the edge: `section`, `index` (from 0) and `line` (from 1). An edge has 20 references at most. |
| `warnings` | The parts of the policy that the map cannot read. There are 100 warnings at most. After them, one more line gives the number of the other warnings. |
| `truncated` | `true` when the map is cut. See the limits below. |
| `updated_at` | The version of the live policy. |

The node kinds are `group`, `tag`, `user`, `host`, `cidr`, `autogroup`, `internet` (`autogroup:internet`, the internet
through an exit node), `any` (`*`) and `unknown`.

The map has these limits. Above a limit, the map stops and sets `truncated` to `true`:

| Limit | Value |
|---|---|
| Nodes | 1500 |
| Edges | 3000 |
| References of one edge | 20 |
| Source, destination and access combinations that one map examines | 100000 |

A selector that a rule gives two times counts one time.

The map reads JSON and HuJSON (comments and trailing commas). headscale validates the policy. The map does not: it
shows a warning for each part that it cannot read, and it never blocks an apply.

The map gives these errors:

| Status | Cause |
|---|---|
| 413 | The policy is larger than `POLICY_MAX_BYTES`. |
| 422 | The policy is not a JSON or HuJSON object. Or headscale refuses the request: the answer gives the message of headscale. |
| 502 | headscale does not answer, or its answer is not correct. |

The map never logs policy text.

#### Reachability diff of a draft

`POST /policy/api/map/preview` compares a draft policy with the live policy (#431). It needs `policy.view`. It changes
nothing. The body is the same as the body of the preview: `{"policy": "<text>"}`. The answer has the fields of the
graph of the draft, and these fields:

| Field | Content |
|---|---|
| `diff.added` | The edges of the draft that the live policy does not have. Each edge has the rule references of the draft. |
| `diff.removed` | The edges of the live policy that the draft does not have. Each edge has the rule references of the live policy. |
| `diff.changed` | The `from` and `to` pairs that have an added and a removed edge, for example new ports. |
| `diff.removed_nodes` | The nodes of the removed edges that the draft does not have. |
| `diff.members_added`, `diff.members_removed` | The group members (`group`, `member`) that the draft adds or removes. |
| `diff.new_paths`, `diff.removed_paths` | The number of paths that the draft adds or removes. A path is an edge with each group replaced by its members. Thus a new group member gives new paths, but no new edge. |
| `diff.paths_truncated` | `true` when a policy has more than 100000 paths. The numbers of paths are then too low. |
| `live_truncated` | `true` when the map of the live policy is cut. The diff can then show edges that are not changes. |
| `updated_at` | The version of the live policy. |

An edge is the same in the two policies when all its fields are the same, but not its rule references. Thus a rule
that only moves is not a change.

When you push **Preview** in the console, the console also sends the draft to this API. Under the text diff, it shows
a summary, for example "Reachability: 3 new paths, 1 removed path". Under the summary, it shows the added edges and
members (`+`) and the removed edges and members (`-`), with their rule references. It shows 50 lines at most. If the
API fails, the summary says "not available" and the text diff stays. The summary does not replace the check of
headscale.

The API gives the same errors as the map. These errors are also possible:

| Status | Cause |
|---|---|
| 413 | The draft is larger than `POLICY_MAX_BYTES`. |
| 422 | The body has no `policy`, the draft is empty, or the draft is not a JSON or HuJSON object. |

The API never logs policy text.

#### Selectors that match no node

The Overview shows one `info` attention item for each tag, group and user of the live policy that matches no headscale
node (#432). The rules that name such a selector apply to no node. The items obey these rules:

- A tag matches a node that has the tag (both tag models).
- A user matches a node of that user that has no tag. A user that is only a tag owner or a group member gets no item.
- A group matches when one of its members matches.
- The item goes away when a node matches the selector.
- The item links to `/policy/map?select=<selector>`. The page comes with #429. Until then, the link gives 404.
- You can acknowledge the item, as all attention items.
- The Overview shows 20 items at most. The policy map shows all of them.
- Only users with `policy.view` see the items.

To find the items, node-control reads the policy, the nodes and the users from headscale each time the Overview loads.
If one of these reads fails, the "Policy" line shows `unknown`.

## Funnel module (optional)

Set `FUNNEL_DB` to make node-control the single admin surface of the `funnel-ingress` app (`apps/funnel-ingress`). The ingress has no admin page of its own. It **pulls** its configuration from here and **reports** what it observes. Without `FUNNEL_DB`, the app registers nothing. The module needs the policy console (`POLICY_DB`), because every ACL change that it makes goes through the confirm-or-revert of the console. The same `ENROLL_ALLOWED_HOSTS` rule (no bare `*`) applies.

The Funnel page is `/funnel`, for users in `FUNNEL_ADMIN_USERS` only, never for tagged nodes. It has these functions:

- **Namespaces** (a name plus allowed port ranges).
  - When you create a namespace, change its ports or delete it, the module generates its ACL entries again. The entries are `tagOwners` for `<prefix><ns>` and one `ingress tag -> <prefix><ns>:<ports>` rule. The module submits them as one policy change.
  - The namespace is `pending` until you confirm that change, `active` after that, and `failed` if the change was reverted. The ingress only ever gets active namespaces.
  - A port change continues to serve the old ports until you confirm it.
  - The module refuses a delete while the namespace has manual routes, or the ingress still reports registered routes in it.
  - If the live policy has comments or trailing commas, the module refuses the change (edit the policy in the policy console). Nothing is dropped silently.
- **Publisher keys**. The module mints them through the headscale API for the user `FUNNEL_KEY_USER`, with the tags that the server fixes (`FUNNEL_TAG` plus `<prefix><ns>`). It ignores other request fields. It shows a key one time and never keeps, logs or audits it. The list shows keys with the namespace tag. Expiry works only on publisher keys.
- **Manual routes**. The namespace must be active. The target must be a headscale node (name or tailnet address) with the namespace tag. The port must be inside the ports of the namespace.
- **Blocked names**. The ingress removes a registered route for the name and refuses a new registration.
- The latest **ingress report** with its age (stale after 90 s), a DNS and certificate checklist for each namespace, and an audit log.

The ingress reaches two machine endpoints on the admin listener: `GET /ingress/v1/config` (with `ETag`, version = hash of the content) and `POST /ingress/v1/state` (1 MiB limit). It reaches them only as a node with `FUNNEL_INGRESS_TAG`. The module refuses a human there, and a tagged node on `/funnel/*`.

| variable | purpose |
|---|---|
| `FUNNEL_DB` | The path of the SQLite database. It enables the module. Put it on the state volume, for example `/var/lib/tailscale/funnel.db`. |
| `FUNNEL_PUBLIC_DOMAIN` | The lower-case DNS name that holds the namespaces (`<service>.<ns>.<domain>`). It must not be under the headscale base domain. |
| `FUNNEL_INGRESS_HOSTNAME` | Optional name that the wildcard record points at, for example `<app>.fly.dev` (it shows in the checklist). |
| `FUNNEL_TAG`, `FUNNEL_NS_TAG_PREFIX`, `FUNNEL_INGRESS_TAG` | Tags: publishers, namespace prefix, the ingress node. The defaults are `tag:funnel`, `tag:ns-`, `tag:funnel-ingress`. |
| `FUNNEL_TAG_OWNERS` | The owners that the module writes into the generated `tagOwners` entries (comma-separated users or groups). |
| `FUNNEL_KEY_USER` | The headscale user NAME that owns publisher keys (resolved to an id when the module mints a key). |
| `FUNNEL_ADMIN_USERS` | The tailnet logins that can use the page and API (required). |
| `FUNNEL_RESERVED_PORTS` | The ports that the ingress uses itself. The default is `8080,9100`. No namespace can allow them (the ingress would refuse the whole configuration). |
| `FUNNEL_DNS_PROVIDER` | Deprecated (#384), optional: `route53` or `cloudflare`. node-control then keeps the record `*.<FUNNEL_PUBLIC_DOMAIN>` that points at `FUNNEL_INGRESS_HOSTNAME`. It checks the record every 10 minutes, and the page shows its status. Prefer `FUNNEL_DDNS` at the compose edge. Not for a Fly.io target. |
| `FUNNEL_DNS_CHECK` | Optional: `lookup`. node-control looks the record `*.<FUNNEL_PUBLIC_DOMAIN>` up every 10 minutes and the page shows whether it points at `FUNNEL_INGRESS_HOSTNAME`. No DNS credentials. Not with `FUNNEL_DNS_PROVIDER`. |
| `FUNNEL_DNS_ZONE` | The ID of the zone that holds the record. |
| `FUNNEL_DNS_CLOUDFLARE_TOKEN` | Cloudflare only: a token that can edit DNS in that one zone. Route 53 uses the standard AWS credentials, for example the instance role. |

> **WARNING:** Do not use `FUNNEL_TAG_OWNERS` to control who can mint keys. Headscale does not check tag ownership when a key is created or used. The controls are the fixed tags and the user gate.

## WireGuard peers of tailguard nodes (optional)

Set `TAILGUARD_DB` to manage the WireGuard peers of tailguard nodes (`apps/tailguard`) in node-control (#393). Each peer has an owner, an expiry, a revoke action and audit entries. Without `TAILGUARD_DB`, the module registers nothing.

The node is unattended and node-control never connects to it. The peer agent on the node pulls its peer set from node-control over the tailnet (`POST /tailguard/v1/pull` on the admin listener). Thus a node behind NAT, or a node that is often off, works.

How node-control knows the node:

- WhoIs gives the tags and the node name of the caller. There is no agent token.
- Only a node with `TAILGUARD_TAG` can pull. Another node gets 403. A person gets 403.
- The answer has the peers of the calling node only. It has no pre-auth key, API key or admin credential (ADR 0006).

Approval of a node:

1. The node reports the public key of its WireGuard server with each pull.
2. On its first pull, the node is "waiting for approval". It gets no peers. An Attention item shows it.
3. Run `wg show wg0 public-key` on the node. Compare the key with the key on the page.
4. Approve the node. Give the endpoint that clients connect to (`host:port`), the client network (CIDR) and an optional DNS server.
5. If the node reports another key later, it is pending again. It keeps the peers that it has, but it gets no changes until you approve the new key.

> **CAUTION:** Give a client network inside the `wg0` address range that the peers in `wg0.conf` do not use, for example `10.99.0.128/25` when `wg0` has `10.99.0.1/24`. The agent adds no routes. node-control does not know the addresses of the peers in `wg0.conf`.

Peers:

- **Derived key** (the default). node-control derives the private key and the preshared key from `ENROLL_SECRET_KEY`, the node, the peer id and the epoch. It stores no private key.
- **Client key**. The client makes its own key pair and gives its public key. node-control derives only the preshared key.
- The page shows the client configuration one time, when you add or rotate the peer. Copy it to the device. To show the configuration as a QR code, run `qrencode -t ansiutf8 < client.conf`. A lost configuration needs a rotate.
- **Rotate** moves the peer to the next epoch: a new key and a new preshared key. For a client key, give the new public key.
- **Revoke** removes the peer from the next pull. The agent removes it from `wg0` in one pull interval.
- **Expiry**. Each peer has an expiry (`TAILGUARD_PEER_DAYS`, at most `TAILGUARD_MAX_PEER_DAYS`). The agent keeps the expiry and removes an expired peer, also when node-control is down. **Extend** sets a new expiry.

The page is `/tailguard`. It needs the `enroll` permission: `enroll.view` to read, `enroll.operate` for peers, `enroll.admin` to approve a node. Give these permissions with `ADMIN_USERS` or `ADMIN_CONFIG` (see "Admin roles"). The module has no admin list of its own.

Each pull also gives the status of the node: the last handshake of each peer, the exit node and the egress check. Attention shows a node in these conditions:

- The node waits for approval.
- The node reports a changed key.
- The node did not pull for `TAILGUARD_STALE_AFTER`.
- The egress check of the node failed.
- The node has no exit node.

| variable | purpose |
|---|---|
| `TAILGUARD_DB` | The path of the SQLite database. It enables the module. Put it on the state volume, for example `/var/lib/tailscale/tailguard.db`. It has no private key, but it has the names and owners of the devices. |
| `TAILGUARD_TAG` | The tag of a tailguard node. Only a node with this tag can pull. The default is `tag:tailguard`. |
| `TAILGUARD_PEER_DAYS` | The validity of a new peer, in days. The default is 90. |
| `TAILGUARD_MAX_PEER_DAYS` | The longest validity that an operator can give, in days. The default is 365. |
| `TAILGUARD_STALE_AFTER` | The time without a pull before Attention shows the node. The default is `10m`. The minimum is `1m`. |
| `ENROLL_SECRET_KEY` | Required, at least 16 bytes. The keys come from it. If you change it, every derived key changes: rotate all peers. |
| `ENROLL_ALLOWED_HOSTS` | Required, with no bare `*` (the Host guard of the admin listener). |

In the tailnet policy, let only `TAILGUARD_TAG` reach node-control on the admin port. For example: `{"action": "accept", "src": ["tag:tailguard"], "dst": ["tag:node-control:443"]}`. Use the port of your admin listener.

> **WARNING:** Keep `ENROLL_SECRET_KEY` secret. A person who has it and the peer id can calculate the private key and the preshared key of each derived peer.

## Serve module (optional)

Serve (#117) gives tailnet-only names, with HTTPS, to services that run behind a proxy. An example is a Kubernetes
pod with `funnel-sidecar` in serve mode. The names are not on the public internet. Only devices on the tailnet can
resolve and reach them. It is the headlamp equivalent of `tailscale serve`.

### How it works

- A **service** is one name in the serve zone. It can be an exact name, `grafana.svc.example.com`. It can also be a
  wildcard, `*.apps.svc.example.com`, for an ingress controller behind one proxy.
- Each service has a **reusable ephemeral pre-auth key**. node-control creates the key in headscale, with the tags
  `tag:serve` and `tag:ns-<namespace>`. Every proxy of the service joins the tailnet with that key.
- node-control knows the service of a node from the key that the node joined with. The node sends no name. Thus a
  proxy can get a certificate and a DNS name only for its own service.
- **DNS:** headscale sends the serve zone to node-control (`dns.nameservers.split`). node-control answers on port 53
  of its tailnet address. A name answers the addresses of the online nodes of its service, so it follows the replicas.
- **HTTPS:** `SERVE_CERT_SOURCE` sets where the certificates come from (#334):
  - `ca` (the default): node-control signs a certificate for the name of the service. It uses your CA, or a
    self-signed CA. The proxy makes its own key, and the key never leaves the proxy. Each device must trust the CA.
  - `acme`: node-control gets one wildcard certificate, `*.<zone>`, from a public ACME CA (for example Let's
    Encrypt) with the DNS-01 challenge. It gives this certificate and its key to each proxy of a service. Devices
    trust the certificate with no change. See "Certificates from an ACME CA".

### Environment

| Variable | Meaning |
|---|---|
| `SERVE_DB` | The path of the SQLite database. It turns serve on. Put it on the state volume. |
| `SERVE_ZONE` | The DNS zone that node-control answers, for example `svc.example.com` (required). See "The zone". |
| `SERVE_BASE_DOMAIN` | The headscale MagicDNS `base_domain` (required). Serve checks that the zone is outside it. |
| `SERVE_USER` | The headscale user, name or id, that owns the service keys (required). |
| `SERVE_KEY_TTL` | The life of a service key. The default is `2160h` (90 days). Rotate before it ends. |
| `SERVE_CERT_TTL` | The life of a certificate. The default is `720h` (30 days). The maximum is `2160h`. |
| `SERVE_DNS_REFRESH` | How often the answers follow the nodes. The default is `15s`. |
| `SERVE_NODE_TAG`, `SERVE_NS_TAG_PREFIX` | The tags on the service keys. The defaults are `tag:serve` and `tag:ns-`. |
| `SERVE_CA_CERT`, `SERVE_CA_KEY` | Optional: your CA or intermediate, in PEM. Without them, serve makes a self-signed CA. |
| `NODE_CONTROL_STATE_KEY` | Required for a self-signed CA. It encrypts the CA key in the database. |
| `SERVE_DNS` | `off` turns off the DNS listener (for tests). |
| `SERVE_CERT_SOURCE` | `ca` (the default) or `acme`. See "Certificates from an ACME CA". |

**WARNING:** Without `SERVE_CA_*` and without `NODE_CONTROL_STATE_KEY`, serve does not start. It never keeps a CA key
in clear.

### Certificates from an ACME CA

With `SERVE_CERT_SOURCE=acme`, node-control gets the serve certificate from an ACME CA with the DNS-01 challenge. The
ACME CA cannot connect to a tailnet-only name, thus HTTP-01 is not possible. DNS-01 needs one thing: the serve zone
must be a zone in public DNS that you control. node-control writes only the `_acme-challenge` TXT records there. The
names of the services stay private, because node-control answers them on the tailnet only.

- node-control orders one certificate for `*.<zone>`. A wildcard covers one label only. Thus for a deeper service,
  for example `*.apps.<zone>` or `a.b.<zone>`, it adds the wildcard of the parent (`*.apps.<zone>`, `*.b.<zone>`). Only these wildcards go to the Certificate Transparency logs, not the names of the
  services.
- When you add a service that needs a new wildcard, node-control orders a new certificate at once.
- node-control renews the certificate at two thirds of its life (for Let's Encrypt, about 30 days before it expires).
  It checks every `SERVE_ACME_CHECK`. If an order fails, the old certificate stays in use, the Serve page shows the
  error, and node-control tries again after 5 minutes.
- node-control keeps the ACME account key and the certificate key in the serve database, encrypted with
  `NODE_CONTROL_STATE_KEY`. A restart does not make a new order.
- Each proxy gets the certificate and its key through `POST /serve/v1/cert`, as before. Only a node that joined with
  the key of a service gets them.

| Variable | Meaning |
|---|---|
| `SERVE_ACME_EMAIL` | The contact address of the ACME account (required). |
| `SERVE_ACME_DNS` | The DNS provider for DNS-01 (required): `googlecloud`, `route53`, `cloudflare` or `rfc2136`. |
| `SERVE_ACME_DIRECTORY` | The ACME directory URL. The default is Let's Encrypt production, `https://acme-v02.api.letsencrypt.org/directory`. For tests, use Let's Encrypt staging, `https://acme-staging-v02.api.letsencrypt.org/directory`. |
| `SERVE_ACME_CHECK` | How often node-control checks the certificate. The default is `1h`. The range is `1m` to `24h`. |
| `SERVE_ACME_RESOLVERS` | Optional: the DNS resolvers, `host:port` separated by commas, that node-control uses to check that the TXT record is visible. The default is the resolvers of the host. |
| `LEGO_CA_CERTIFICATES` | Optional: a PEM file of extra roots to trust for the ACME directory (for a private ACME CA). |

The credentials of the DNS provider are environment variables with the names of the [lego](https://go-acme.github.io/lego/dns/) library:

| `SERVE_ACME_DNS` | Credentials |
|---|---|
| `googlecloud` | Workload identity or application default credentials (no variable), or `GCE_SERVICE_ACCOUNT_FILE`. `GCE_PROJECT` if the project is not found by itself. |
| `route53` | The AWS SDK chain: an instance or task role, EKS workload identity (IRSA), or `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`. Optional `AWS_HOSTED_ZONE_ID`, `AWS_ASSUME_ROLE_ARN`. |
| `cloudflare` | `CF_DNS_API_TOKEN` (a token with `Zone:DNS:Edit` on the zone). |
| `rfc2136` | `RFC2136_NAMESERVER` (`host:port` of the primary), `RFC2136_TSIG_KEY`, `RFC2136_TSIG_SECRET`, `RFC2136_TSIG_ALGORITHM` (for example `hmac-sha256.`). |

Give these credentials the smallest scope: write access to the serve zone only.

**CAUTION:** Do a first test with Let's Encrypt staging. Production has rate limits, and a wrong DNS setup can use
them up. A staging certificate is not trusted by devices.

To change a site from `ca` to `acme`:

1. Put the serve zone in public DNS, or delegate it to a provider in the list. Do not add records for the services.
2. Upgrade each serve proxy (`funnel-sidecar`) to 0.19.0 or later. An older proxy gets `426` and keeps its old
   certificate until that certificate expires.
3. Set `SERVE_CERT_SOURCE=acme`, `SERVE_ACME_EMAIL`, `SERVE_ACME_DNS` and the credentials. Remove `SERVE_CA_CERT`
   and `SERVE_CA_KEY`: serve does not start with them and `acme`.
4. Restart node-control. Look for the log line `serve acme: certificate in place`, or open the Serve page.
5. The proxies take the new certificate at their next renewal. To use it at once, restart them.

`GET /serve/ca.crt` gives `404` with `acme`: devices need no extra CA.

On Kubernetes you can also let cert-manager make the certificates of the serve proxies. See `serve.certificate` in
the tailnet-connector chart README.

### The zone

Tailnet devices answer every name under the MagicDNS `base_domain` themselves. They do not send those names to a
split resolver. Thus the serve zone must be outside the base domain, and serve does not start otherwise.

- Use a zone in a domain that you own, for example `svc.example.com` next to `tailnet.example.com`. The zone needs no
  public DNS records, because only tailnet devices send queries for it to node-control.
- Do not use a name that is on the public internet. A device asks node-control only while it is on the tailnet.

Set the split in `headscale.yaml` one time. The address is the tailnet IPv4 address of node-control:

```yaml
dns:
  nameservers:
    split:
      svc.example.com:
        - 100.64.0.1
```

Get the address with `headscale nodes list`. node-control keeps it while its state volume stays.

### The Serve page

The console has a Serve page (`/serve`, #129) for users with `serve.view`. It has the same layout as the Funnel
page. It shows these items:

- The zone, the CA fingerprint, a link to download the CA, and the `dns.nameservers.split` lines for headscale.
- Each service, with its state, its namespace, its keys and when they expire, and its proxies with their addresses.

Users with `serve.admin` also see the controls to add a service, add a key, retire the old key and delete a
service. A new key shows one time only, in a side panel, with a sample `funnel-sidecar` environment. To delete a
service, type its name. The Activity page records each change, without the key. The Overview page shows a service
with no online proxy, and a key that expires within 14 days or has expired.

A service has no rename. To change a name, delete the service and add it again, because the name is in its
certificate.

### Add a service

Use the Serve page, or the API below.

1. Open the API on the tailnet, as a user with `serve.admin`:

   ```sh
   curl -X POST http://node-control/serve/services -H 'Content-Type: application/json' \
     -d '{"name": "grafana", "namespace": "mon"}'
   ```

2. Copy `auth_key` from the answer into the secret of the proxy. node-control shows the key one time only.
3. Start the proxy with that key (see "Serve mode" in the funnel-ingress README).

A name without the zone gets the zone added: `grafana` becomes `grafana.svc.example.com`. For an ingress
controller, use `*.apps`: the controller then serves `<anything>.apps.svc.example.com`. A wildcard certificate covers
one label only, so `a.apps` verifies and `a.b.apps` does not.

### Rotate a key

1. Add a key: `POST /serve/services/<id>/keys`. The service now has two keys, and nodes on either key belong to it.
2. Put the new key into the secret of the proxies, and restart them.
3. Retire the old key: `DELETE /serve/services/<id>/keys/<key id>`. headscale expires it. Nodes on it leave the DNS
   answers and get no new certificate.

A service has two keys at most.

### Remove a service

`DELETE /serve/services/<id>` expires its keys in headscale and removes the name from DNS. A proxy that is still
running keeps its tailnet identity until it stops, because the key is ephemeral. It gets no new certificate.

### Trust the CA

Give users `http://node-control/serve/ca.crt`. Each device must trust it once (the system store, or the browser).
`GET /serve/state` shows the fingerprint of the CA, so a user can check the file. With `SERVE_CERT_SOURCE=acme`, this
step is not necessary.

### API

| Route | Permission | What it does |
|---|---|---|
| `GET /serve` | `serve.view` | The Serve page |
| `GET /serve/state` | `serve.view` | The zone, the CA fingerprint, each service with its keys and nodes, and whether the caller may change them |
| `POST /serve/services` | `serve.admin` | Add a service. The answer holds the auth key, one time. |
| `DELETE /serve/services/{id}` | `serve.admin` | Remove a service and expire its keys |
| `POST /serve/services/{id}/keys` | `serve.admin` | Add a key (rotation) |
| `DELETE /serve/services/{id}/keys/{key}` | `serve.admin` | Retire a key |
| `GET /serve/ca.crt` | none | The CA certificate (`404` with `SERVE_CERT_SOURCE=acme`) |
| `POST /serve/v1/cert` | a node with `tag:serve` | Sign the node's CSR for the name of its service |

## Tailnet DNS module (optional)

The tailnet DNS module (#286) makes node-control the resolver of the tailnet names. `docs/dns.md` tells how all
parts of headlamp use DNS. A bridge client with a tailnet
grant can then open a tailnet service by its name, not only by its tailnet address. Tailnet devices also get the
names that you add here.

### Why bridges need it

The xray of a bridge resolves each name before it applies the routing rules. It uses public resolvers through the
exit node. A public resolver does not know a MagicDNS name or a headscale `dns.extra_records` name. For a name with
split DNS, it gives the public address. The tailnet rule of the client then does not match, and the connection fails.

### What node-control answers

node-control answers on port 53 of its tailnet address. Serve uses the same listener. A query goes to these sources, in
this order. The first source that has the name, or the zone of the name, gives the answer:

1. The records that you add with the API below.
2. The headscale `dns.extra_records`. node-control reads them from its own netmap.
3. The zones that you add with the API below (#285). A name in a zone that has no record does not exist
   (`NXDOMAIN`).
4. The serve zone (see "Serve module").
5. The MagicDNS names of the nodes, `<given name>.<base_domain>`. node-control reads the nodes from the headscale API.

An address in an answer is always a tailnet address (`100.64.0.0/10` and `fd7a:115c:a1e0::/48`). node-control
refuses each other name. It never sends a query to another resolver.

#### Record types

A record has one type (#285). The default type is `A`.

| `type` | Data | Answer |
|---|---|---|
| `A` (or `AAAA`) | One of `addresses` (one to 8 fixed tailnet addresses), `node` (the given name of one headscale node) or `tag` (for example `tag:llm-proxy`: the online nodes with that tag) | The A and AAAA records of the addresses. A `node` or `tag` target follows the nodes. |
| `CNAME` | `target`: a DNS name | The CNAME. When node-control has the target name, the answer also contains its records. |
| `TXT` | `text`: one to 8 strings of printable ASCII, each 255 bytes or less | The TXT record |
| `SRV` | `target`, `port` (1 to 65535), `priority` and `weight` | The SRV record |

A record name must have two labels or more. It must not be under the MagicDNS `base_domain`, and it must not be in the
serve zone. A wildcard is not possible. Only a `CNAME`, `TXT` or `SRV` name can have labels that start with `_`, for
example `_http._tcp.example.com`. The module keeps 256 records or fewer.

#### Rules: answers per user or tag

A record can have rules (#285). A rule gives other data to some clients:

- `users`: tailnet logins, for example `alice@example.com`. The match ignores the case.
- `tags`: tags, for example `tag:dev`. A client matches when its node has one of the tags.

node-control finds the client with WhoIs on the source address of the query. The first rule that matches the client
gives the answer. A client that no rule matches gets the data of the record. A record without rules answers all
clients the same.

The data of a rule has the type of its record. A rule without data hides the name from its clients: they get no
record of that type. A record with rules can have no data of its own: then only the clients of a rule get an answer.
A record has 16 rules or fewer, and a rule has 16 users and tags or fewer.

NOTE: Rules apply only to queries that come to node-control from a tailnet address. A bridge sends its queries from
the address of its exit node, thus all clients of a bridge get the answer for that node.

#### Zones

A zone (#285) makes node-control answer all names under it. A name in the zone that has no record does not exist. One
split line in headscale then sends the full zone to node-control, and a record in the zone needs no split line of its
own. A zone must not be under, or contain, the MagicDNS `base_domain` or the serve zone. The module keeps 32 zones or
fewer. A zone holds no records: when you delete it, its records stay.

### How a bridge uses it

node-control sends the resolver to each bridge with `tailnet_access` `all` or `grants`, with the credentials. The
resolver is the address of node-control and a list of names. The list has each record name, each `extra_records`
name, each zone, the serve zone and the MagicDNS `base_domain`.

The agent adds node-control as the first DNS server of xray, for these names only. xray then gets a tailnet address. The tailnet rule of a granted client sends the connection to the tailnet. See
"What it writes into the xray config" in the ingress-agent README. A bridge with `tailnet_access` `off` gets no
resolver.

NOTE: The DNS of xray is the same for all clients of a bridge. A client without a grant also gets the tailnet address
of a name in the list. The block rule of the agent then stops its connection. Before #286, that client got the public
address of the name.

### Environment

| Variable | Meaning |
|---|---|
| `TAILNET_DNS_DB` | The path of the SQLite database. It turns the module on. Put it on the state volume. |
| `TAILNET_DNS_REDIS` | `1` keeps the records in the shared Redis of `REDIS_URL` and turns the module on. No volume is necessary. Do not set it together with `TAILNET_DNS_DB`. `REDIS_URL` alone does not turn the module on. |
| `TAILNET_DNS_EXTRA_RECORDS_FILE` | Optional. The absolute path of the headscale `dns.extra_records_path` file. node-control writes its records into it (see "Give tailnet devices the records"). The name must end in `.json`, and its directory must exist. |
| `TAILNET_DNS_REDIS_KEY` | The key prefix in Redis. The default is `<FLY_APP_NAME or TAILNET_HOSTNAME>:dns`. The records are in the hash `<prefix>:records`, the zones are in the hash `<prefix>:zones`, and the audit log is in the list `<prefix>:audit`. |
| `TAILNET_DNS_REFRESH` | How often the answers follow the nodes and the netmap. The default is `15s`. The range is `2s` to `10m`. |
| `TAILNET_DNS_LISTEN` | `off` turns off the DNS listener (for tests). |
| `SERVE_ZONE` | Optional. The module adds the serve zone to the names of a bridge, and refuses a record in it. |
| `SERVE_BASE_DOMAIN` | Optional. The module uses it when the netmap does not give the MagicDNS `base_domain`. |

The module needs a policy that gives `dns.admin` to a user. Without it, node-control does not start.

### Set up the module

1. Set `TAILNET_DNS_DB`, or set `TAILNET_DNS_REDIS=1` with `REDIS_URL`. Then restart node-control.
2. In the headscale policy, let the bridges reach node-control on TCP port 53. Use the bridge tag
   (`ENROLL_INGRESS_TAG`) and the tag or the address of node-control. For example, add
   `{"action": "accept", "src": ["tag:ingress"], "dst": ["tag:node-control:53"]}`. The tags of the grant groups need
   no rule, because the lookups use the tailscaled of the exit node.
3. Send `GET /dns/state`. Make sure that `listening` is `true` and that `bridge` has a `server`.
4. Wait for the next sync of the bridges (5 minutes or less), or change a device to start a sync.

WARNING: Without the policy rule of step 2, xray cannot resolve the names in the list. A lookup of these names fails,
and the names never go to the public resolvers.

### Give tailnet devices the records

headscale has no API for DNS. node-control can give its records to headscale in two ways.

#### The records file

This is the recommended way. Use it when node-control and headscale share a directory, for example on the compose
stack. Then node-control writes its records into the file of `dns.extra_records_path`. When the file changes,
headscale reads it again and sends the records to all tailnet devices. Each device then resolves the names itself,
also when node-control stops. To set it up, do these steps:

1. Create the file with an empty list, for example `printf '[]\n' > /srv/headlamp/data/dns/extra-records.json`.
2. Mount its directory into headscale (read only) and into node-control (read and write).
3. In `headscale.yaml`, set `dns.extra_records_path` to the path of the file in headscale.
4. Set `TAILNET_DNS_EXTRA_RECORDS_FILE` to the path of the file in node-control.
5. Restart headscale and node-control.

**CAUTION:** headscale does not start when the file does not exist. Do step 1 before step 3.

**CAUTION:** Mount the directory, not the file. node-control replaces the file with a new file. A mount of the file
keeps the old file, and headscale does not see the change.

**CAUTION:** node-control writes the full file. It removes all other records from it. Put static records in
`dns.extra_records` of `headscale.yaml`.

The file contains only the `A` records without rules. headscale keeps only A and AAAA records. It sends the same
records to all devices. A `CNAME`, `TXT` or `SRV` record, and a record with rules, are not in the file. Only
node-control answers them, thus tailnet devices need a split line for them (see "Split DNS"). The DNS page shows
where each record is served.

node-control writes one record for each name and address, with the type `A` or `AAAA`. It writes the file only when
the records change. A failed refresh does not change the file. `GET /dns/state` shows `extra_records_file`, the time
of the last write and the last error.

NOTE: The resolver of a tailnet device gives one address of each type for a name. With a `tag` target, a device
thus gets one node, and node-control gives all of them. When that node goes offline, it leaves the file at the next
refresh. A name with no online node leaves the file, and the device then gets the public answer of the name, if
there is one.

#### Split DNS

Use it when node-control and headscale do not share a directory, for example on Fly.io. Also use it for the records
that the file does not contain, and for zones. `GET /dns/state` shows a `split` line for each zone, and for each
record that is not in the file and not in a zone. Add the lines to `headscale.yaml`, and restart headscale:

```yaml
dns:
  nameservers:
    split:
      proxy.example.com:
        - 100.64.0.1
```

With split DNS, devices send these names to node-control. When node-control stops, the names do not resolve.

### API

| Route | Permission | What it does |
|---|---|---|
| `GET /dns/state` | `dns.view` | The server, the base domain, the serve zone, the zones, each record with its current answer, the answer of each rule, `in_file` and its zone, the `extra_records` names, the records file and its last write, the `split` lines, the resolver for bridges and the last error |
| `POST /dns/records` | `dns.admin` | Add a record. The body is `{"name", "type", the data of the type, "rules", "note"}`. |
| `PUT /dns/records/{name}` | `dns.admin` | Change the type, the data, the rules or the note of a record. A record has no rename. |
| `DELETE /dns/records/{name}` | `dns.admin` | Remove a record |
| `POST /dns/zones` | `dns.admin` | Add a zone. The body is `{"name", "note"}`. |
| `DELETE /dns/zones/{name}` | `dns.admin` | Remove a zone. Its records stay. |
| `GET /dns` | `dns.view` | The DNS page of the console |

Example:

```sh
curl -X POST http://node-control/dns/records -H 'Content-Type: application/json' \
  -d '{"name": "llm-proxy.example.com", "tag": "tag:llm-proxy"}'
curl -X POST http://node-control/dns/zones -H 'Content-Type: application/json' \
  -d '{"name": "corp.example.com"}'
curl -X POST http://node-control/dns/records -H 'Content-Type: application/json' \
  -d '{"name": "app.corp.example.com", "addresses": ["100.64.0.10"],
       "rules": [{"tags": ["tag:dev"], "addresses": ["100.64.0.20"]}, {"users": ["alice@example.com"], "node": "lab"}]}'
curl -X POST http://node-control/dns/records -H 'Content-Type: application/json' \
  -d '{"name": "_http._tcp.corp.example.com", "type": "SRV", "target": "app.corp.example.com", "port": 8080}'
```

The Activity page records each change.

### The DNS page

The console has a **DNS** page in the configure group, for users with `dns.view`. It shows:

- the server, the listener and the MagicDNS domain,
- the zones, with the number of records in each,
- the records, with the type, the data, the current answer and the rules with their answers,
- where each record is served: the headscale file, or node-control only,
- the extra-records file, its last write and its last error,
- the `nameservers.split` lines to add to `headscale.yaml`.

A user with `dns.admin` adds, changes and deletes zones and records on the page. In the form, write the data of a
record on one line:

| Type | Data |
|---|---|
| `A` | Addresses separated by commas, `node:<name>` or `tag:<name>` |
| `CNAME` | A name |
| `TXT` | The text |
| `SRV` | `priority weight port target` |

Write one rule on each line: `<logins and tags> = <data>`.

## Tasks module (optional)

The module gives scheduled checks that drive a browser script on one of your nodes, with retries, alerts and observability. A task names a script, a node (or a set of tags), a schedule and what to do with the result.

node-control selects an eligible node and gives the script and its secrets to the [`task-runner`](../task-runner/README.md) on that node. It follows the run to its end and applies the retry, alert and notification rules. The script is generic: it opens pages, reads a value and returns a small JSON object. This repository holds nothing about what the task checks.

```
 operator ──tasks.sh / /tasks page──▶ node-control (tasks module) ──── HGET/HSET ────▶ Redis
 (tailnet user)                       │  config, scripts, secrets,                    hash node-control:tasks
                                      │  state and run history, scheduler,            (values encrypted)
                                      │  alerts, metrics, heartbeat
                                      │  start / poll / cancel, over the tailnet
                                      ▼
                                   node (tailnet) ── task-runner :9100 ── rootless container: Chromium + script
```

The module is in `internal/tasks`. The admin listener (`:80`) serves the admin API and page, gated by the tailnet identity of the caller. A Redis failure never stops node-control. The tasks routes answer `503` until the store opens. The module tries again in the background, after 30 s, then 1, 2 and every 5 minutes. After the store opens, the schedule continues from memory.

### Activation and environment

The module is on only when `REDIS_URL`, `NODE_CONTROL_STATE_KEY` and `TASKS_RUNNER_TOKEN` are all set. Otherwise, it logs `tasks module inactive: not set: ...` with the names of the absent variables, and stays off (no routes, no top-bar entry). When the module is on, a bad value stops startup with a message that names the variable and never a secret. `REDIS_URL` and `NODE_CONTROL_STATE_KEY` are the same as for the Tailscale state (see above). The tasks data is always encrypted, and `STATE_ALLOW_PLAINTEXT` does not apply to it.

| variable | default | purpose |
|---|---|---|
| `REDIS_URL` | | Secret. The shared Redis (see the table above). |
| `NODE_CONTROL_STATE_KEY` | | Secret. It encrypts every stored value (AES-256-GCM, each value bound to its Redis field name). |
| `TASKS_RUNNER_TOKEN` | | Secret. The bearer token that the node runners accept (their `RUNNER_TOKEN`). |
| `TASKS_ADMIN_USERS` | | Comma-separated tailnet logins that can use the page and API. Required when the module is on. Tagged nodes never have access. |
| `TASKS_RUNNER_TAG` | `tag:task-runner` | The headscale tag that a node must have to run any task (matches `^tag:[a-z0-9][a-z0-9-]{0,62}$`). The module never probes nodes without it, and they never receive the runner token or the secrets of a task. |
| `SESSIONS_TAG` | unset | The headscale tag of the nodes that offer interactive browser sessions (same form as `TASKS_RUNNER_TAG`, for example `tag:browser-session`). Unset: no page, no routes, no nav item. It needs the tasks module to be on. |
| `TASKS_RUNNER_PORT` | `9100` | The port of the runner on the nodes, 1 to 65535. |
| `TASKS_NTFY_URL` | `https://ntfy.sh` | The base URL of the ntfy server for alerts and failure messages. |
| `TASKS_POLL_SECONDS` | `5` | How often an attempt that runs asks its runner for the status, 1 to 60. |
| `TASKS_METRICS_ADDR` | unset | `host:port` of the metrics listener, for example `:9091` (host can be empty, port numeric). Unset: no listener. |
| `TASKS_HEARTBEAT_SECRET` | unset | The NAME of a stored secret (letters, digits, `_`, at most 64) whose value is a heartbeat ping URL. Unset: no heartbeat. |

The module requires the Host guard of the admin listener, like the policy console. When the module is on, `ENROLL_ALLOWED_HOSTS` must list the host names that the admin listener answers to. An unset, empty or `*` value stops startup. The guard protects the page and API from DNS rebinding.

Rollout:

1. Give every runner node the runner tag in headscale.
2. Write the tailnet ACL rule that opens the runner port, with that tag as the destination.

The module ignores a node without the tag, even when a task names it.

The tag is what node-control trusts with the runner token and the task secrets. It is trusted because the `tagOwners` of the policy decides who can have it when a node registers (`tailscale up --advertise-tags` is checked against it). On 0.28 and later, only an admin changes the tags of a node after that (`headscale nodes tag` or the API). The storage of tags depends on the headscale version, and node-control reads both forms:

- headscale 0.28 and later (unified model): a node has one `tags` list. Tags and user ownership exclude each other. A tag on a user-owned (tag-less) node removes its user ownership, and only a new authentication with empty tags undoes that.
- Older headscale (legacy model): forced tags, which an admin sets, plus valid tags. A node can request valid tags at any time with `--advertise-tags`, and gets them when `tagOwners` lets its user own them.

> **WARNING:** List ONLY the admin or service identity as owner of the runner tag in `tagOwners`, never human users whose devices are not runners. The `tagOwners` entry of the policy is the trust boundary for the runner tag.

The safest way to tag a node is as an admin. Use `headscale nodes tag`, `scripts/headscale-tag-node.sh` below, or a pre-auth key with that tag as its ACL tag. A node that only advertises the tag gets it only if the policy lets its user own it.

The helper needs `HEADSCALE_URL` and `HEADSCALE_API_KEY`, or `HEADSCALE_API_KEY_CMD` that prints the key. To use the helper, do these steps:

1. Run `scripts/headscale-tag-node.sh show --node <given-name>`.
2. Read the model that it prints (`unified` or `legacy`).
3. Run `scripts/headscale-tag-node.sh add --node <given-name> --tag tag:task-runner` without `--yes` to see the plan.

   The plan is `tags: [...] -> [...]`, or `forced: [...] -> [...]` on a legacy server.

4. Run the same command with `--yes` to apply it.

   The command keeps the other tags of the node. It must do this because the API replaces the whole set: `tags` on the unified model, the forced tags on the legacy model. It then reads the node again to check the result.

5. Run `show` again. The runner tag shows under `tags` (unified) or `forced` (legacy).

> **WARNING:** On the unified model, a tag on a node with no tags removes its user ownership. For this reason, the helper also requires `--allow-ownership-change` there.

A given name follows the reported hostname of the node until you set it with `headscale nodes rename` (see "Names in headscale" above). Thus rename the runner nodes if `node` targets must not depend on what a runner reports.

### Task configuration

The configuration is one JSON object, `{"tasks": {"<id>": {...}}}`. The decode is strict: unknown fields, trailing data, a duplicate task id and a bad value are all errors. The module reports every problem with its task and field.

A task id matches `^[a-z0-9][a-z0-9._-]{0,63}$`. `config` and `secrets` are reserved, because they would clash with the API paths. `scheduler` is also reserved, because it is the label of the heartbeat in metrics and logs. Durations are Go duration strings (`"90s"`, `"12h"`). The module refuses a bare number, because its unit would be a guess.

```json
{
  "tasks": {
    "check-balance": {
      "script": "check-balance.js",
      "params": { "account_url": "https://example.com/account" },
      "target": { "tags": ["tag:region-xx"], "online": true },
      "schedule": { "every": "12h", "jitter": "30m" },
      "timeout": "3m",
      "retry": { "attempts": 3, "backoff": ["2m", "10m"] },
      "secrets": ["LOGIN", "PASSWORD"],
      "healthcheck": "CHECK_BALANCE_PING",
      "alert": {
        "when": { "field": "balance", "op": "<", "value": 10 },
        "cooldown": "24h",
        "notify": {
          "topic": "NTFY_TOPIC",
          "priority": "high",
          "title": "{task}: balance is low",
          "message": "Balance is {balance}"
        }
      },
      "on_failure": {
        "cooldown": "24h",
        "streak": 1,
        "notify": {
          "topic": "NTFY_TOPIC",
          "title": "{task} failed ({class})",
          "message": "{reason} {detail}"
        }
      },
      "on_recovery": {
        "notify": {
          "topic": "NTFY_TOPIC",
          "title": "{task} recovered",
          "message": "{task} succeeded again"
        }
      }
    }
  }
}
```

A complete placeholder file is in [`examples/private-repo/fly/node-control/tasks/tasks.example.json`](../../examples/private-repo/fly/node-control/tasks/tasks.example.json).

| field | required | default and rules |
|---|---|---|
| `script` | yes | The file name of a stored script: no `/`, `\` or `..`. A push also needs the name to match `^[A-Za-z0-9._-]{1,64}$`. |
| `params` | no | A JSON object that the script gets as `params`. |
| `target` | yes | Either `node` or `tags`, never both. `node` is the headscale **given name** of the node, exactly. The module never matches the host name that a node reports, because any node can claim any host name. With `tags`, a node must have all of them. If two nodes have the same given name, the target is ambiguous: the attempt fails with `ambiguous target` and the module contacts nothing. In both cases, only nodes with the runner tag (`TASKS_RUNNER_TAG`) are candidates. `online: true` skips nodes that headscale reports offline. |
| `schedule.every` | yes | At least `1m`. |
| `schedule.jitter` | no | `0s`. The next run is `now + every ± jitter` (uniform), never sooner than `every / 2`. |
| `timeout` | no | `3m`. From `1s` to `30m` (the runner counts whole seconds). The runner enforces it. |
| `retry.attempts` | no | `1`. 1 to 10 attempts for each sequence. |
| `retry.backoff` | with attempts > 1 | A list of positive durations. Entry *n* is the wait after failed attempt *n*. The last entry repeats. |
| `secrets` | no | The names of stored secrets that the script gets as `secrets.<NAME>`. The runner gives secrets and params to the container in environment variables. Thus the module refuses a push when the JSON of the secret values of a task plus its params JSON is more than 100000 bytes. |
| `healthcheck` | no | The NAME of a secret that holds a healthchecks-style ping URL. |
| `alert.when` | with `alert` | `field` (a numeric result field), `op` (one of `<` `<=` `>` `>=` `==` `!=`) and `value` (number). |
| `alert.cooldown` | no | `24h`. It must be positive. |
| `alert.notify`, `on_failure.notify`, `on_recovery.notify` | with the block | `topic` (a secret NAME: the ntfy topic is never in the config. `ntfy.sh` is a public service where the topic name is the only access control, so keep a long random topic as the secret), `priority` (`min`, `low`, `high`, `max`; any other value is the ntfy default), `title`, `message`. |
| `on_failure.cooldown` | no | `24h`. It must be positive. |
| `on_failure.streak` | no | `1`. From 1 to 100. The module sends the failure message only when the failure streak is this value or more. With `2`, one failed sequence sends nothing, and a second failed sequence in a row sends the message. The failure ping does not wait for the streak. |
| `on_recovery` | no | Needs `on_failure`. The module sends this message one time, on the first success after a failure message went out. If the send fails, the next success tries again. |

The module replaces `{name}` in a title or message. In an alert, it uses the scalar result field of that name. In a failure message, it uses `task`, `reason`, `class` (the failure class, see below) and `detail`. `detail` gives the node counts of `no eligible node`, for example `tagged 2, matching 1, online 0`. It is empty for other reasons. In a recovery message, it uses `task`.

An unknown name stays as written, so a mistake in the name is visible. `{task}` is also available in alert text. The module refuses a placeholder with a colon.

A candidate node for a task has the runner tag and matches `target` (and is online when `online` is set). Its runner must answer its health check as reachable and idle. A candidate node must also have a tailnet IPv4 address. Among the candidates, the module prefers the node that last ran the task successfully, then the least busy node, then the lowest name. If none is eligible, the attempt fails with `no eligible node`. A runner that refuses the token (`401`) counts as unhealthy. node-control logs `runner rejected the token` with the name of the node, one time for each process start.

### Script contract

A script is a CommonJS module that exports `run` (`module.exports = { run }` or `module.exports = fn`). The call is `run({ page, params, secrets, log })`:

- `page` is a Playwright page of a new headless Chromium context (runs share nothing).
- `params` and `secrets` are objects.
- `log(msg)` writes a line to the log tail of the run. That tail is visible only from `GET /v1/runs/{id}` (`log_tail`) of the runner itself. node-control does not keep or show it.

The script returns a small JSON object. The runner refuses a result that is not an object or is larger than 4096 bytes (the run fails and says why). To fail the run, throw or return a rejected promise. The task-runner README gives details and the isolation of the container. A commented example is in [`examples/private-repo/fly/node-control/tasks/scripts/check-balance.example.js`](../../examples/private-repo/fly/node-control/tasks/scripts/check-balance.example.js).

The module scrubs secret values (replaced by `***`) from the reason and the result of the run before it keeps or shows them.

> **WARNING:** Do not return a secret from a script, even though the module scrubs secret values.

### HTTP API

Every route is on the admin listener and needs a tailnet user from `TASKS_ADMIN_USERS`. Anyone else, and every tagged node, gets `403` with an empty body. While the store is not open, each route except the page and its static files answers `503 {"error":"degraded"}`. Errors have the shape `{"error":"..."}`. A push that fails validation adds `"problems": [...]`.

Every `POST` and `PUT` needs `Content-Type: application/json`, also `POST /tasks/{id}/run`, which has no body. Otherwise, the answer is `422 {"detail":"Content-Type must be application/json"}`. For example:

`curl -X POST -H 'Content-Type: application/json' -d '{}' "$NODE_CONTROL_URL/tasks/check-balance/run"`

Answers are `Cache-Control: no-store`. Times are RFC 3339 UTC.

| method and path | answer |
|---|---|
| `GET /tasks` | The HTML page (static files at `/tasks/static/tasks.css` and `tasks.js`), served also while degraded. |
| `GET /tasks.json` | A list of task views, sorted by id (`[]` before the first config). |
| `GET /tasks/{id}` | One task view; `404 {"error":"unknown task"}`. |
| `POST /tasks/{id}/run` | Start a run now: `202 {"run_id":"..."}`; `409` a run already executes; `404` unknown task; `503` the app is in shutdown. |
| `GET /tasks/{id}/runs` | The newest 50 runs of the task, newest first, as run views; `404` unknown task. |
| `GET /runs/{id}` | One run view, from the attempts that execute now and the history of every task; `404 {"error":"unknown run"}`. |
| `DELETE /runs/{id}` | Cancel a run that executes: `204`; `409` when the run is recorded as running or queued but does not execute in this process; `404` unknown or finished. |
| `GET /tasks/config` | `{"config": {...}, "scripts": {"name": "text"}}`: the live config (defaults applied) and the scripts that it references; `404 {"error":"no config"}` before the first push. |
| `PUT /tasks/config` | Body `{"config": {...}, "scripts": {"name": "text"}}`. Add `?dry_run=1` (or `true`) to validate only. Answer `200 {"tasks": {added, changed, removed}, "scripts": {added, changed, removed}, "dry_run": bool}`, plus `"pending_write": true` when the module could not write to Redis yet. `413` for a body over 1 MiB or a script over 256 KiB. `422` for an invalid body, a script name outside `^[A-Za-z0-9._-]{1,64}$`, an invalid config (`problems`), a reserved task id, a task that names a secret that is not stored (**push secrets first**), a task whose secrets and params exceed the 100000-byte limit of the runner, or a script that is not in the body and not stored. |
| `GET /tasks/secrets` | `[{"name": "...", "set": true}]`. Values are never returned. |
| `PUT /tasks/secrets` | Body `{"NAME": "value", ...}`: at most 64 names (`^[A-Za-z0-9_]{1,64}$`), each value 1 to 4096 bytes, body at most 64 KiB. `200 {"stored": [names]}` (plus `pending_write`); `413`; `422` with a message that never echoes a value or a bad name. |

Task view:

- `id`, `script`, `target`, `every`.
- `running` (bool).
- `running_run` (a run view or null).
- `last_success`.
- `last_result` (result of the newest successful run).
- `streak`.
- `attempt` (above 0 while a retry is pending).
- `next_run` (the retry time during a retry sequence).
- `stale`.

A task is stale when it is overdue for a success. This is true in two conditions:

- Its last success is older than twice `every`.
- It never succeeded, and it failed for real or its first run is more than a minute late. A cancel, or a run that a shutdown or restart cut short, does not count as a failure here.

Run view:

- `id`, `task`, `node`, `attempt`.
- `state` (`queued`, `running`, `succeeded`, `failed`, `lost`, `cancelled`).
- `reason`, `started`, `ended`.
- `duration_ms` (null until the run ended).
- `result`.
- `script_sha` (SHA-256 of the script that ran).
- `notify_outcome`, for example `alert=sent ping=sent`. `suppressed`: a cooldown held the message back. `held`: the failure streak is below `on_failure.streak`. `recovery=sent`: the run sent the `on_recovery` message.
- `class` (`transient`, `structural` or `unknown` for a failed or lost run; empty for other states and for runs from before 0.20.0).
- `counts` (on a `no eligible node` failure only, else null): `tagged`, `matching`, `online`, `address` and `healthy`. Each is the number of nodes left after that filter (see the list below).
- `detail` (the counts as text, for example `tagged 0`; empty for other reasons).

The API never exposes the location of a run on its node.

A push replaces the config and the scripts that it references as a whole. Nothing deletes a stored script or secret: they stay, unreferenced, until you remove them from Redis manually. Consequences:

- `tasks.sh` always sends every referenced script. A raw API caller can PUT a config that names a script without its text in `scripts`. The module then silently uses the stored text of that name, even an old orphan.
- If you remove a task id, its state and history stay in Redis. `GET /tasks.json`, `GET /tasks/{id}`, `GET /tasks/{id}/runs` and `GET /runs/{id}` only look at configured tasks, so they no longer show them. If you add the same id again, that state continues: its streak, a pending retry, its next run and the alert and failure-message cooldowns. Use a new id for a new start.

### Storage

All data is in one Redis hash, `node-control:tasks`, on the shared Redis. `NODE_CONTROL_STATE_KEY` encrypts each value, and each value is bound to its field name, so a value copied to another field does not decrypt. Fields: `config`, `script:<name>`, `secret:<name>`, `secrets-index`, `state:<task>` and `runs:<task>`.

The store reads every field one time when it opens, and then serves all data from memory. After that, it only writes (one `HSET` for each changed field), and it reads with `HGET` only at open. Nothing polls Redis, which is important on a Redis billed per command.

Timestamps that drive behaviour (next run, retry time, last success, the alert and failure-message cooldowns) are absolute times. Thus a restart continues exactly where it stopped, and an expired cooldown needs no cleanup. When a write fails, the value stays in memory, and the next write tries it again (the API says `pending_write`). The scheduler continues with Redis down.

The module can find a stored value that it cannot use. The value may not decrypt, for example after a change of `NODE_CONTROL_STATE_KEY`. The config may no longer pass validation, or a state or history field may not decode. This does not keep the module closed. The module logs the field by name (`task store field unusable, ...`, never its value) and treats it as absent:

- A bad config reads as no config.
- A secret that the module cannot read is not listed.
- A bad state or history starts empty.

`tasks.sh push` (with its secrets) repairs it. Only a failure to reach Redis keeps the routes at `503`.

History has limits. The module keeps the newest 200 runs for each task. It also drops the oldest runs to keep the whole `runs:<task>` field under 256 KiB. The module cuts a stored reason at 512 bytes, and keeps a result larger than 8 KiB as `{"truncated": true}`.

### Retry, failure and alert semantics

A *sequence* is the attempts that one scheduled (or manual) run makes. An attempt that fails with attempts left stores the attempt number and its due time, and returns. Nothing sleeps: the scheduler wakes at that time, and a restart continues the backoff.

Only the last failed attempt of a sequence counts. It increments `streak` and sends the failure ping. It also sends the failure message when `on_failure` is set and `streak` is `on_failure.streak` or more, at most once per its cooldown. A structural failure (see the class table below) is always the last attempt. The module skips the retries left, because they cannot succeed, and sends the failure message at once.

A success resets `streak` and schedules the next run. A manual run (`POST /tasks/{id}/run`) drops a pending retry and starts at attempt 1. It follows the same retry, alert and failure rules, but does not move a future scheduled time.

Tasks that share one node: use `retry.attempts` of at least 2, with a short backoff. Two tasks due at the same moment can both see the runner of the node as idle before one of them starts. The attempt of the other task then fails with `node busy`. That is a failed attempt by design, so without a retry it would count as a failed sequence.

Example with `"attempts": 3` and `"backoff": ["2m", "10m"]`:

1. Attempt 1 fails. The wait is 2 minutes.
2. Attempt 2 fails. The wait is 10 minutes.
3. Attempt 3 fails. The result is one failure message, `streak` + 1, and the next scheduled run at the normal interval.

If attempt 1 fails with `no eligible node` (structural), the module does not retry. It sends the failure message after attempt 1 and schedules the next run at the normal interval.

An attempt fails with a short reason, such as:

- `script not found: <name>`.
- `secret not configured: <names>`.
- `no eligible node`.
- `ambiguous target`.
- `node busy`.
- `timeout`. The runner enforces the timeout. node-control cancels a run that is still reported as running 10 s after it.
- The error text of the script.
- `bad result: ...`.

Each failed or lost attempt has a failure class. The class tells if a retry can fix the failure:

| reason | class | what to do |
|---|---|---|
| `node busy`, `timeout`, `runner unreachable`, `runner lost the run`, `cannot list nodes`, an error of the start call to the runner | `transient` | Nothing, if it does not repeat. A retry can fix it. |
| `no eligible node`, `ambiguous target`, `script not found: <name>`, `secret not configured: <names>` | `structural` | Change the setup. A retry cannot fix it, so the module does not retry. |
| the error text of the script, `bad result: ...` | `unknown` | Read the reason. A script cannot set its own class. |

`no eligible node` is structural also when a node is offline for a short time. The run then gives the node counts, for example `no eligible node (tagged 2, matching 1, online 0)`. The counts stop at the first filter with no node left:

1. `tagged`: the nodes with the runner tag (`TASKS_RUNNER_TAG`). `tagged 0` means that no node has the tag.
2. `matching`: of those, the nodes that match `target`.
3. `online`: of those, the nodes that are online. When `target.online` is not set, every matching node counts.
4. `with address`: of those, the nodes with a tailnet IPv4 address.
5. `healthy`: of those, the nodes whose runner health probe passed. A runner that is busy or refuses the token is not healthy.

The Tasks page shows the reason, the counts and the class of each failed run. The Attention item of a failing task gives the class and, for a reason that the module wrote, the reason with its counts. It does not show the error text of a script.

When `alert` is set, the module evaluates the condition on every successful run. A result without the field, or with a non-number there, is a failed attempt (`bad result`), not a silent pass.

A true condition sends the alert, unless a cooldown runs or the same message is in the send process at that time. Only a successful send stores the cooldown, so after a failed send the next run tries again. A false condition clears the cooldown. The module makes at most three attempts for an ntfy send: the first send and two retries. It retries only after a transport error, `429` or `5xx`. The wait is 1 s before the first retry and 2 s before the second retry.

With `healthcheck` set, the module fetches the ping URL after every successful sequence, and `<url>/fail` after a failed one.

Crash behaviour: the module stores the cooldown only after ntfy accepted the message. During a send, the module holds back a second send of the same message in memory only. The app can stop (or a deploy can cut a send off) between the send and the store of the cooldown. The next run then sends the message again. A crash can duplicate an alert or a failure message, but can never suppress one.

#### Lost runs, cancel and restart

- `lost` means that node-control cannot tell how a run ended. The runner reported it unknown (it restarted and forgot it, `runner lost the run`), or could not be reached until 30 s after the timeout (`runner unreachable`). It is a failure like any other for retries and the streak.
- At start, a startup sweep finds runs that a previous process left as `queued` or `running` (the process was killed during an attempt). The sweep cancels each on its node when the record gives its location, and records it as `lost` with the reason `node-control restarted`. The sweep notifies nobody and changes no state, so the module retries the persisted attempt number. Overdue tasks then start after a random delay of up to 10 s each, so they do not all start at the same time.
- A graceful shutdown cancels the attempts that run on their nodes, and records them as `failed` with the reason `shutdown`. They are not counted (also not in metrics), and nobody is told about a deploy. The app gives all its modules one shared 5 s stop budget. Thus the tasks module waits at most 3 s for its attempts (each node cancel gets 1 s of that) and then closes Redis. The startup sweep of the next start finds a run whose cancel did not get through. The module abandons a notification that is in the send process when the process exits. At worst, a later run sends it again.
- Cancel (`DELETE /runs/{id}`) works on an attempt that executes in this process. It cancels the run on its node, records `cancelled` and ends the sequence. There is no retry, no streak and no failure message, and the next run is scheduled normally. A cancel that races an attempt that just finished can answer `204` while the run stays recorded as it ended.

### Metrics

With `TASKS_METRICS_ADDR` set, a read-only listener answers `GET /metrics` (Prometheus text format 0.0.4). Every other path is `404` and every other method is `405`. It has **no authentication by design** and serves counters and gauges only. Labels are limited to task ids, node names, run states, failure classes and notification kinds. They never hold a result value, an account, a secret or a URL.

> **WARNING:** Bind the metrics listener on a private network only, because it has no authentication. The listener uses the network of the machine, not the tailnet. Publish no port for it. On Fly.io, with no `[[services]]` in `fly.toml`, only the Fly private network can reach it. Thus any app in the same Fly organisation network can read it. The content (ids, counts, states) is of low sensitivity but not secret.

The module logs a listen error one time and continues to work. Values are in memory: counters restart at zero with the process.

| metric | type | labels |
|---|---|---|
| `task_runs_total` | counter | `task`, `node`, `state`, `class` (finished attempts; an attempt that a shutdown cuts short is not counted). `class` is `transient`, `structural` or `unknown` for a failed or lost attempt, and empty for other states. |
| `task_run_duration_seconds` | summary (`_sum`, `_count`) | `task` |
| `task_alert_sent_total` | counter | `task`, `kind` (`alert`, `failure`, `ping`), `ok` (`true`, `false`) |
| `task_notify_failures_total` | counter | `task` |
| `task_failure_streak` | gauge | `task` |
| `task_last_success_timestamp_seconds` | gauge | `task` (absent until a success) |
| `task_next_run_timestamp_seconds` | gauge | `task` (the retry time while a retry is pending) |

The module drops the gauges of a task that leaves the config. Its counters stay until restart. The module counts the heartbeat ping under `task="scheduler"`, `kind="ping"`. To scrape it, set `TASKS_METRICS_ADDR` and point your Prometheus at that address on the private network. On Fly.io, add a `[metrics]` block to `fly.toml`:

```toml
[env]
  TASKS_METRICS_ADDR = ":9091"

[metrics]
  port = 9091
  path = "/metrics"
```

Set `healthcheck` on every task. A node-control in a crash loop runs the interrupted attempt again at each start. The startup sweep records the old one as `lost`, and the module retries the persisted attempt. The scheduler heartbeat still pings at every start. Only the per-task healthchecks (and the staleness rule below) notice that no task ever completes.

Useful alerts:

- `time() - task_last_success_timestamp_seconds > 2 * <every seconds>` (the same rule as `stale`).
- `task_failure_streak >= 2`.
- `increase(task_notify_failures_total[1d]) > 0` (a message that did not go out).
- `increase(task_runs_total{class="structural"}[1h]) > 0` (a failure that a retry cannot fix: change the setup).

### Heartbeat

With `TASKS_HEARTBEAT_SECRET` set, node-control sends a GET to the ping URL stored under that secret name, one time at start and then every hour. A dead-man's switch in a healthchecks-style service alerts when node-control stops (or the whole scheduler is stuck). The module reads the secret at each ping, so you can push it after start. It logs the outcome when the outcome changes: an absent secret at info level, a failed ping at warn level. The next ping tries again. The URL never shows in a log line, an answer or a metric label.

### Log events

The module writes structured log lines (`log/slog`, key=value fields). They hold event names, ids and outcomes only, never a script, a param, a secret or a URL:

- `run_started` (task, run, attempt).
- `node_chosen` (task, run, node, attempt).
- `attempt_result` (task, run, node, attempt, state, dur_ms, reason).
- `retry_scheduled` (task, run, node, attempt, state, reason).
- `alert_evaluated` (task, hit, outcome).
- `notify_result` (task, kind, outcome).
- `ping_result` (task, kind, outcome). The heartbeat logs under task `scheduler` and only when its outcome changes.

Warnings logged one time for each process start: `ambiguous task target` (task, node) and `runner rejected the token` (node). Store events are `tasks store open`, `tasks store unavailable, ...`, `task store field unusable, ...` (field) and `task store write failed, serving from memory`.

### Trust model

> **WARNING:** Treat `TASKS_ADMIN_USERS` as people who can run code on your nodes. The runner executes JavaScript from anyone who can push a config.

The code runs as a rootless podman container. The container has a read-only root file system, all capabilities dropped, memory and pid limits, a timeout, and one run at a time. An unprivileged service user starts it. The `task-runner` Ansible role adds a kernel firewall rule that keeps that user (and so every container) off loopback, the LAN and the tailnet. The rule leaves the public internet open.

In the tailnet ACL, allow the runner port from node-control only, with the runner tag as the destination. The app never sends the runner token or the secrets of a task to a node without that tag.

> **WARNING:** Let only operators push scripts. The public internet is open to the container, so a pushed script can send anything that it can read to any host. This includes the secrets that it got. For this reason, `TASKS_ADMIN_USERS` is important.

node-control sends secrets with each run over the tailnet, and the runner gives them to the container through its environment. The runner never writes them to its own files, and removes the script directory of the run after the run. But while a container exists, podman holds its configuration, also the environment variables, in the storage of the service user. The values are also in the memory of the runner (and swap, if enabled).

> **WARNING:** Treat the service user and disk of the node as temporary holders of secrets.

node-control keeps secrets encrypted in Redis, never returns them from the API, never logs them, and scrubs them out of stored reasons and results.

### Operations

[`scripts/tasks.sh`](../../scripts/tasks.sh) is the CLI client. It needs `curl` and `jq`, `sops` for secrets, and a tailnet node whose user is in `TASKS_ADMIN_USERS`. `NODE_CONTROL_URL` is the base URL. Keep the config, the scripts and the encrypted secrets in your private repo:

```
tasks.sh check  --file tasks.json --scripts scripts     # validate on the server (dry run)
tasks.sh diff   --file tasks.json --scripts scripts     # what a push would add (+), change (~), remove (-)
tasks.sh push   --file tasks.json --scripts scripts --secrets secrets.sops.json
tasks.sh pull   --file tasks.json --scripts scripts     # write the live state back to the files (no secrets)
```

`push` does these steps:

1. It does the check and shows the diff.
2. It asks you.
3. It sends the secrets first, because a task can only name secrets that are already stored.
4. It sends the config and scripts.
5. It verifies that the live state equals the files.

Git is the long-term store of config, scripts and encrypted secrets. node-control never reads git, and only holds the live copy in Redis. The header of the script lists the flags, environment and exit codes.

### Browser sessions (optional)

With `SESSIONS_TAG` set, the admin listener serves a **Browser** page (`/sessions`). On this page, an admin starts and stops a short-lived interactive browser on a tagged node and opens it from the tailnet. The `task-runner` of the node does the work (see its README for `RUNNER_SESSION_BIND`). The app only relays, over the same bearer token and port as task runs.

| Route | What |
|---|---|
| `GET /sessions` | The page: one row for each tagged node with a status dot, a length choice (30 min, 1 h, 4 h), Start, Stop, a countdown and an Open link while the session runs. It refreshes every 5 s. |
| `GET /sessions.json` | `{"nodes":[{"id","name","available","session":null or {"id","state","started_at","expires_at","port","reason"},"url"}]}`. A node whose runner cannot be reached shows `available: false`, never an error and never "no session". |
| `POST /sessions/{node}/start` | JSON body `{"ttl_seconds":N,"idle_seconds":N}` (both optional; defaults 3600 and 900; the runner enforces 60 to 14400 and 60 to 3600). `201` with the node view. `409` busy, or more than one node has this name. `422` settings refused. `503` node list not available, node offline, node without a tailnet IPv4 address, node not reachable, or sessions disabled on that node. `404` for an unknown name or a node without the tag. |
| `POST /sessions/{node}/stop` | `204`, also when nothing runs. `404` for an unknown name or a node without the tag. `409` more than one node has this name. `503` node list not available, node offline, node without a tailnet IPv4 address, or node not reachable. |

`{node}` is the headscale given name of the node. The app never contacts a node without `SESSIONS_TAG`, and that node never receives the runner token.

The Open link points at the given name of the node and the session port. When the given name is not a plain host name, the link uses the tailnet IPv4. The link uses plain http inside the tailnet. The link never uses a public address. The app logs every start and stop with the node and the login of the admin (`session started`, `session stopped`). It never logs the runner token or the session token.

The link carries the access token of the session (`path=websockify%3Ftoken%3D...`). The app returns it only to authorised admins, only for a session that runs, and scrubs it from error text.

Trust model:

- There is no stored browser profile.
- The ACL controls who can reach the session. Allow the session port only to the people who must have it.
- The session token is random for each session, is in the link, and ends with the session. It prevents use of the endpoint by other pages and users on allowed devices.
- Only the logins in `TASKS_ADMIN_USERS` can start and stop a session.
- A session ends by itself when its length runs out or when it stays idle, and nothing is kept after that.

> **WARNING:** Do not share the link. The token shows in the browser history of the operator and in the address bar of the page while the session is open. A stop of the session invalidates the link.

Behaviour to know:

- A session that runs makes the node report `busy`. Scheduled tasks pinned to that node then fail with "node busy" or "no eligible node" until the session ends (up to its length).
- The Open link uses the tailnet name of the node when it resolves on the device of the operator (MagicDNS). Otherwise, it uses the tailnet IPv4. The published port follows `task_runner_listen_addr` of the runner role. The link does not support an IPv6-only listen address.
- The link can show before noVNC listens. A click in the first seconds can be refused: try again.
- If you close the last browser window, Chrome only opens again. The desktop right-click menu lists a minimized window, and has no Exit entry. A session ends by Stop, its length, the idle timeout, or if its display or bridge stops.
- A node whose runner has sessions disabled answers `404` to the status call and shows `available: false`.
- The link uses `resize=remote&quality=9`. The remote desktop changes to the size of your browser tab (1:1 pixels, no blur from a change of scale). It follows the tab when you resize the window. There is no maximum size (the memory limit of the container is the limit).

noVNC works in CSS pixels, so on a HiDPI display the browser still enlarges the image by the device pixel ratio. Two tabs on one session with different sizes resize the shared desktop against each other.

## Build and run

```
make build                 # bin/node-control, CGO off
docker build -t node-control .
```

The image is `alpine` (so a shell is available for `fly ssh console`), with the binary at `/usr/local/bin/node-control` and `app/` at `/srv/app`. `ARG TSVERSION` only documents the tailscale.com release, and fails the build if `go.mod` pins another one. Without `REDIS_URL`, the tailscale state is on the volume mounted at `/var/lib/tailscale` (see `fly.toml`). With `REDIS_URL`, the state is in Redis (see "Tailscale state"). Deploy with the overlay procedure from the repository `CLAUDE.md` (section 2.5).

## Tests

```
go vet ./... && go test ./...
go test -race ./...
```

The tests need no cloud access: providers and headscale are fake HTTP servers, and the core runs on plain TCP, not on tsnet.

## Trial, cutover and canary helpers

These scripts only read (see "Compromised bridge" for `profile-canary.sh`).

- `scripts/parity.sh <python-url> <go-url>` fetches `/nodes.json`, `/status`, `/tailnet/status` and `/enroll/devices` from both apps. It normalises JSON with `jq -S` and prints a unified diff. It exits with 1 on any difference. It needs `curl` and `jq`.
- `scripts/measure-memory.sh <fly-app> [seconds=300] [status-url]` samples the process RSS and `MemAvailable` every 10 s over `fly ssh console` while it requests `status-url`. It then prints min `MemAvailable`, max RSS and PASS/FAIL against these limits: `MemAvailable` above 20% of `MemTotal` and RSS below 205 MB. Run it on the trial app before cutover.

`measure-memory.sh` finds the process by its executable (`/usr/local/bin/node-control`, through `scripts/probe.sh`). It requires exactly one match and prints the pid and `comm` in every sample. `make test-node-control-scripts` tests that logic and the argument checks without `fly`.
