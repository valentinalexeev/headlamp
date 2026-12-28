#!/usr/bin/env bash
# OS matrix for the Ansible roles (#170). Runs every role in check mode and then for real against a throwaway systemd
# container that stands for one target image, with a real headscale in a second container.
# Usage: scripts/test/ansible-os/run.sh <ubuntu-minimal|ubuntu-server|debian13> [role ...]
# Needs docker, ansible-playbook with community.docker and ansible.posix, go, curl.
# The host container uses the native architecture of the docker engine (amd64 on CI, arm64 on an arm64 Mac), #178.
# Emulated amd64 (qemu-user) has no netfilter netlink (nft, iptables, so tailscaled fails) and no mount namespaces
# (systemd sandbox settings fail with 226/NAMESPACE): those are limits of the emulator, not of the roles.
# ANSIBLE_OS_PLATFORM=linux/amd64 forces a platform (for example to check the amd64 download paths).
# APPLY="<role> ..." limits the real apply to these roles (default: all); the other roles run in check mode only.
# ANSIBLE_OS_VARS=<file> adds a vars file that wins over the test values (for example reality_acme_challenge, #568).
# E2E_KEEP=1 keeps the containers. Prints one "RESULT <os> <role> <check> <apply>" line for each role.
set -u
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
os="${1:?usage: run.sh <ubuntu-minimal|ubuntu-server|debian13> [role ...]}"; shift
case "$os" in
  ubuntu-minimal) base=ubuntu:26.04; extra="" ;;
  # The package set of the Server image on top of the minimal base.
  ubuntu-server) base=ubuntu:26.04; extra="ubuntu-server-minimal" ;;
  debian13) base=debian:13; extra="" ;;
  *) echo "unknown OS '$os'"; exit 2 ;;
esac
roles=("$@")
[ $# -gt 0 ] || roles=(tailscale route-provisioner tailscale-userspace-socks reality-ingress ingress-agent task-runner tailguard)
for c in docker ansible-playbook go curl python3; do command -v "$c" >/dev/null || { echo "SKIP: $c is not installed"; exit 0; }; done
platform="${ANSIBLE_OS_PLATFORM:-linux/$(docker version -f '{{.Server.Arch}}')}"
echo "platform $platform"

sfx=$(od -An -N3 -tx1 /dev/urandom | tr -d ' \n')
net="hlos-$sfx"; hs="hlos-hs-$sfx"; host="hlos-$os-$sfx"; img="hl-os-$os"
T="$(mktemp -d)"
cleanup() {
  if [ "${E2E_KEEP:-}" = 1 ]; then echo "kept: $host $hs $T"; return; fi
  docker rm -f -v "$host" "$hs" >/dev/null 2>&1; docker network rm "$net" >/dev/null 2>&1; rm -rf "$T"
  # The image is large; KEEP_IMAGE=1 keeps it for the next run.
  [ "${KEEP_IMAGE:-}" = 1 ] || docker rmi "$img" >/dev/null 2>&1
}
trap cleanup EXIT
die() { echo "FATAL: $*"; exit 1; }

docker build -q --platform "$platform" -t "$img" --build-arg BASE="$base" --build-arg EXTRA="$extra" "$root/ansible/tests/os-matrix" >/dev/null \
  || die "image build"
docker network create "$net" >/dev/null || die "network"

# headscale over plain HTTP on the test network. Tagged keys: tag:exit (the node of the tailscale role, auto-approved as
# an exit node), tag:socks (the second node of tailscale-userspace-socks) and tag:tailguard (the node of tailguard).
hsv="$(tr -d '[:space:]' < "$root/HEADSCALE_VERSION")"
mkdir -p "$T/hs"
cat > "$T/hs/config.yaml" <<YAML
server_url: http://$hs:8080
listen_addr: 0.0.0.0:8080
metrics_listen_addr: 127.0.0.1:9090
grpc_listen_addr: 127.0.0.1:50443
noise:
  private_key_path: /var/lib/headscale/noise_private.key
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
derp:
  server:
    enabled: true
    region_id: 999
    region_code: t
    region_name: t
    stun_listen_addr: 0.0.0.0:3478
    private_key_path: /var/lib/headscale/derp.key
    automatically_add_embedded_derp_region: true
  urls: []
  auto_update_enabled: false
database:
  type: sqlite
  sqlite:
    path: /var/lib/headscale/db.sqlite
dns:
  magic_dns: false
  override_local_dns: false
policy:
  mode: database
unix_socket: /var/lib/headscale/hs.sock
log:
  level: warn
YAML
chmod 644 "$T/hs/config.yaml"
docker run -d --name "$hs" --network "$net" -v "$T/hs:/etc/headscale:ro" "ghcr.io/juanfont/headscale:$hsv" serve >/dev/null || die "headscale"
hx() { docker exec -i "$hs" headscale "$@"; }
for _ in $(seq 40); do hx users list >/dev/null 2>&1 && break; sleep 1; done
hx users create svc >/dev/null || die "headscale not ready"
printf '%s' '{"tagOwners":{"tag:exit":["svc@"],"tag:socks":["svc@"],"tag:tailguard":["svc@"]},"acls":[{"action":"accept","src":["*"],"dst":["*:*"]}],"autoApprovers":{"exitNode":["tag:exit"]}}' \
  | hx policy set -f /dev/stdin >/dev/null || die "policy"
svc_id="$(hx users list -o json | python3 -c 'import json,sys;print([u["id"] for u in json.load(sys.stdin) if u["name"]=="svc"][0])')"
key() { hx preauthkeys create -u "$svc_id" -e 1h --tags "$1" -o json | python3 -c 'import json,sys;print(json.load(sys.stdin)["key"])'; }
k_exit="$(key tag:exit)"; k_socks="$(key tag:socks)"; k_tg="$(key tag:tailguard)"
# The containers of tailguard run in the docker engine inside the host container: they cannot use the name resolver
# of this network, so they reach headscale by its address.
hs_ip="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$hs")"

# The host: systemd as PID 1. Privileged for /dev/net/tun, nftables and the nested rootless podman.
# /var/lib/task-runner is an anonymous volume: Ansible does not report the overlay root of a container in its mount
# facts, so the free-disk preflight of task-runner finds no mount. A VM has a real root mount (#178).
# /var/lib/docker is an anonymous volume too: the docker engine of tailguard cannot use overlay2 on the overlay root.
# /var/lib/containerd as well: docker.io on Ubuntu keeps its images in the containerd image store there.
# The ACME CA of reality-ingress is this host itself: a test run must not send orders to the real CA.
docker run -d --platform "$platform" --name "$host" --hostname "$host" --network "$net" --privileged --cgroupns=host \
  --add-host acme-v02.api.letsencrypt.org:127.0.0.1 \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock -v /var/lib/task-runner -v /var/lib/docker \
  -v /var/lib/containerd "$img" >/dev/null || die "host"
for _ in $(seq 60); do
  s="$(docker exec "$host" systemctl is-system-running 2>/dev/null)"; case "$s" in running|degraded) break ;; esac; sleep 1
done

# reality-ingress uses its default pins: the official xray and caddy images by digest, with the sha256 of each file.
ssh-keygen -q -t ed25519 -N '' -C "matrix-user-ca" -f "$T/user_ca"
cat > "$T/vars.yml" <<YAML
tailscale_version: "$(tr -d '[:space:]' < "$root/TAILSCALE_VERSION")"
headscale_login_server: "http://$hs:8080"
tailscale_authkey: "$k_exit"
tailscale_hostname: "exit-$os"
route_hosts_direct: [example.com]
socks_hostname: "socks-$os"
socks_exit_node: "exit-$os"
socks_authkey: "$k_socks"
ingress_host: relay.example.com
ingress_name: ingress-1
reality_private_key: "$(python3 -c 'import base64,os;print(base64.urlsafe_b64encode(os.urandom(32)).decode().rstrip("="))')"
reality_public_key: fakePublicKey_for-tests
reality_short_id: 0123abcd
enroll_upstream: "127.0.0.1:8081"
hy2_enabled: false
# Docker gives the container its embedded resolver.
ingress_guard_resolvers: ["127.0.0.11", "127.0.0.53"]
ingress_agent_src: "$root/apps/ingress-agent"
ingress_agent_token: "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
task_runner_src: "$root/apps/task-runner"
task_runner_token: "$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')"
task_runner_image_archive: "$T/run-image.tar"
task_runner_guard_resolvers: ["127.0.0.11", "100.100.100.100", "fd7a:115c:a1e0::53"]
task_runner_min_free_mb: 64
task_runner_min_free_disk_mb: 64
# ssh-ca (#345): a throwaway user CA made for this run; its private key is deleted with the run directory.
ssh_ca_user_ca_keys: ["$(cat "$T/user_ca.pub")"]
# tailguard (#392): the image built from this checkout, loaded from an archive; the exit node is the tailscale node.
tailguard_image: "headlamp-test/tailguard:0.0.0-matrix"
tailguard_image_archive: "$T/tailguard-image.tar"
tailguard_hostname: "tg-$os"
tailguard_authkey: "$k_tg"
tailguard_login_server: "http://$hs_ip:8080"
tailguard_exit_node_prefix: "exit-$os"
tailguard_lan_access: "0"
tailguard_bind_addr: "0.0.0.0"
tailguard_peers:
  - name: test-peer
    public_key: "$(python3 -c 'import base64,os;print(base64.b64encode(os.urandom(32)).decode())')"
    allowed_ips: ["10.99.0.2/32"]
    preshared_key: "$(python3 -c 'import base64,os;print(base64.b64encode(os.urandom(32)).decode())')"
YAML
# BRIDGE=1 (#235): the host is a bridge, as in the exit-node-vm/openstack README "Bridge node". It joins with no exit
# routes, and the run checks that headscale shows none for it. The matrix has no second exit node, and the socks role
# points at this host, so with BRIDGE=1 leave tailscale-userspace-socks out of APPLY (its check mode still runs).
[ "${BRIDGE:-}" = 1 ] && echo "tailscale_advertise_exit_node: false" >> "$T/vars.yml"
# A tiny stand-in run image: the matrix checks the install, not Chromium.
docker pull -q --platform "$platform" busybox:1.37 >/dev/null && docker save -o "$T/run-image.tar" busybox:1.37 || die "run image"
if printf ' %s ' "${roles[*]}" | grep -q ' tailguard '; then
  docker build -q --platform "$platform" --build-arg TSVERSION="$(tr -d '[:space:]' < "$root/TAILSCALE_VERSION")" \
    -t headlamp-test/tailguard:0.0.0-matrix "$root/apps/tailguard" >/dev/null \
    && docker save -o "$T/tailguard-image.tar" headlamp-test/tailguard:0.0.0-matrix || die "tailguard image"
fi

# The connection settings go in the inventory, so tasks delegated to localhost keep the local connection.
printf 'all:\n  hosts:\n    %s:\n      ansible_connection: community.docker.docker\n      ansible_python_interpreter: /usr/bin/python3\n' "$host" > "$T/hosts.yml"
# Check mode of the apt module needs python3-apt, which a minimal image does not have (README "Supported systems").
# One retry: a mirror sometimes fails one apt run (a flake, not a role result).
for attempt in 1 2; do
  docker exec "$host" sh -c 'apt-get update -qq && apt-get install -y -qq --no-install-recommends python3-apt' \
    >"$T/python3-apt.log" 2>&1 && break
  [ "$attempt" = 2 ] && { tail -n 5 "$T/python3-apt.log"; die "python3-apt"; }
  sleep 10
done

play() { # role mode(check|apply) -> rc
  local role="$1" mode="$2" extra=()
  [ -n "${ANSIBLE_OS_VARS:-}" ] && extra+=(-e "@$ANSIBLE_OS_VARS")
  [ "$mode" = check ] && extra+=(--check)
  # task-runner binds to the tailnet address, which only exists after the tailscale role.
  if [ "$role" = task-runner ]; then
    local ip; ip="$(docker exec "$host" tailscale ip -4 2>/dev/null | grep -E '^100[.]' | head -n 1)"
    extra+=(-e "task_runner_listen_addr=${ip:-100.64.0.250}")
  fi
  cat > "$T/play-$role.yml" <<EOF2
- hosts: all
  gather_facts: true
  roles: [$role]
EOF2
  ANSIBLE_ROLES_PATH="$root/ansible/roles" ANSIBLE_HOST_KEY_CHECKING=False ANSIBLE_NOCOLOR=1 \
    ansible-playbook -i "$T/hosts.yml" -e "@$T/vars.yml" ${extra[@]+"${extra[@]}"} "$T/play-$role.yml" >"$T/$role-$mode.log" 2>&1
}

# reality-ingress with ACME DNS-01 (#569), after its default apply: the credentials reach Caddy and nothing else, a second
# run changes nothing, a Caddy without the plugin is refused while the old one keeps running, and http-01 removes it all.
reality_dns01() {
  local r=reality-ingress vars="$root/ansible/roles/reality-ingress/tests/dns01-vars.yml" rc=0 tok m
  bad() { echo "$r dns-01: $1"; [ -z "${2:-}" ] || { grep -E '^(fatal|failed|changed): ' "$T/$r-$2.log" | cut -c1-1500; tail -n 25 "$T/$r-$2.log"; }; rc=1; }
  sh_in() { docker exec "$host" sh -c "$1"; }
  tok=$(sed -n 's/^ *CLOUDFLARE_API_TOKEN: *//p' "$vars")
  sh_in 'cp /etc/caddy-ingress/Caddyfile /root/Caddyfile.http01'

  ANSIBLE_OS_VARS="$vars" play "$r" dns01 || { bad "the apply failed" dns01; return 1; }
  sh_in 'systemctl is-active --quiet caddy-ingress' || bad "caddy-ingress does not run"
  [ "$(sh_in 'stat -c "%U:%G %a" /etc/caddy-ingress/acme-dns.env')" = "root:root 600" ] || bad "wrong owner or mode of acme-dns.env"
  sh_in 'grep -q "import /etc/caddy-ingress/dns/cloudflare.caddy" /etc/caddy-ingress/Caddyfile' || bad "the Caddyfile does not import the provider"
  # shellcheck disable=SC2016 # expands in the container
  sh_in 'tr "\0" "\n" < /proc/$(systemctl show -p MainPID --value caddy-ingress)/environ' | grep -xF "CLOUDFLARE_API_TOKEN=$tok" >/dev/null \
    || bad "the running Caddy does not have the token"

  ANSIBLE_OS_VARS="$vars" play "$r" dns01-again && grep -qE 'changed=0 +unreachable=0 +failed=0' "$T/$r-dns01-again.log" \
    || bad "the second run changed something or failed" dns01-again

  # The Caddyfile check of the role depends on this: systemd-run gives the result of a oneshot unit, also without D-Bus.
  sh_in 'systemd-run --quiet --collect --property=Type=oneshot true' || bad "systemd-run fails for a command that passes"
  sh_in 'systemd-run --quiet --collect --property=Type=oneshot false' 2>/dev/null && bad "systemd-run does not report a failed command"

  # The official binary (the sha256 of the role defaults) under another image name: only the check on the host sees it.
  grep -vE '^caddy_image_sha256:|^  (amd64|arm64):' "$vars" | sed "s|^caddy_image:.*|caddy_image: registry.invalid/caddy@sha256:$(printf '0%.0s' $(seq 64))|" \
    > "$T/no-plugin.yml"
  if ANSIBLE_OS_VARS="$T/no-plugin.yml" play "$r" no-plugin; then bad "a Caddy without the plugin was accepted"
  elif ! grep -q 'has no module dns.providers.cloudflare' "$T/$r-no-plugin.log"; then bad "wrong error for a Caddy without the plugin" no-plugin; fi
  sh_in 'systemctl is-active --quiet caddy-ingress' || bad "the refused run stopped caddy-ingress"

  play "$r" http01-again || bad "the return to http-01 failed" http01-again
  sh_in 'test ! -e /etc/caddy-ingress/acme-dns.env && test ! -e /etc/caddy-ingress/acme-dns.json' || bad "credentials are left on the host"
  sh_in 'cmp /root/Caddyfile.http01 /etc/caddy-ingress/Caddyfile' || bad "the http-01 Caddyfile is not the same as before"
  sh_in 'systemctl is-active --quiet caddy-ingress' || bad "caddy-ingress does not run after the return to http-01"
  sh_in 'journalctl --no-pager -o cat' | grep -F "$tok" >/dev/null && bad "the token is in the journal"
  for m in dns01 dns01-again no-plugin http01-again; do
    grep -qF "$tok" "$T/$r-$m.log" && bad "the token is in the Ansible output ($m)"
  done
  [ "$rc" != 0 ] || echo "$r dns-01: ok"
  return "$rc"
}

# reality-ingress with tailnet grant groups (#576): the running xray (its unit, its user, the kernel backstop) reaches the
# SOCKS port of each group, and no other loopback port. A stub stands for the tailscaled of each group.
reality_grants() {
  local r=reality-ingress rc=0 id port probe=/root/grants_probe.py
  bad() { echo "$r grants: $1"; [ -z "${2:-}" ] || tail -n 25 "$T/$r-$2.log"; rc=1; }
  docker cp -q "$root/ansible/roles/reality-ingress/tests/grants_probe.py" "$host:$probe" || { bad "no probe"; return 1; }
  printf 'socks_grant_groups: [{id: g-0a1b2c3d}, {id: g-4e5f6a7b}]\n' > "$T/grants.yml"
  ANSIBLE_OS_VARS="$T/grants.yml" play "$r" grants || { bad "the apply failed" grants; return 1; }

  # 1058 is the port after the last group: the backstop must still drop it.
  docker exec "$host" systemd-run --quiet --unit=grants-probe python3 "$probe" serve 1056 1057 1058 || bad "the stub does not start"
  docker exec "$host" cp -p /etc/xray/config.json /root/config.json.saved
  docker exec "$host" python3 "$probe" configure /etc/xray/config.base.json /etc/xray/config.json || bad "no test config"
  docker exec "$host" systemctl restart xray || bad "xray does not start"
  for id in g-0a1b2c3d:1056 g-4e5f6a7b:1057; do
    port="${id#*:}"
    docker exec "$host" python3 "$probe" ask "$((port + 10000))" "socks-$port 100.64.0.99:80" || bad "no answer through via-tailnet-${id%:*}"
  done
  # Root reaches the stub on 1058, so a failure through xray comes from the backstop.
  docker exec "$host" python3 "$probe" ask 1058 "socks-1058 100.64.0.99:80" || bad "the stub does not answer on 1058"
  docker exec "$host" python3 "$probe" ask 11058 "socks-1058 100.64.0.99:80" 2>/dev/null && bad "xray reaches a loopback port of no group"

  docker exec "$host" systemctl stop grants-probe
  docker exec "$host" cp -p /root/config.json.saved /etc/xray/config.json
  play "$r" no-grants || bad "the return to no groups failed" no-grants
  docker exec "$host" nft list chain inet ingress_guard xray_out > "$T/xray_out.nft" || bad "no xray_out chain"
  grep -q 1056 "$T/xray_out.nft" && bad "the port of a removed group is still open"
  docker exec "$host" systemctl restart xray || bad "xray does not start after the return"
  [ "$rc" != 0 ] || echo "$r grants: ok"
  return "$rc"
}

# A role passes "apply" when the play passes, and a second run changes nothing that is not expected to change.
fails=0
for r in "${roles[@]}"; do
  c=fail; a=fail
  play "$r" check && c=ok
  if [ -n "${APPLY:-}" ] && ! printf ' %s ' "$APPLY" | grep -q " $r "; then
    a=skip
  elif play "$r" apply; then
    a=ok
    case "$r" in
      # The restart handler runs last, so give tailscaled a few seconds to reach Running.
      tailscale) a=fail; for _ in $(seq 20); do
          docker exec "$host" tailscale status --json 2>/dev/null | grep -q '"BackendState": *"Running"' && { a=ok; break; }
          sleep 1; done ;;
      tailscale-userspace-socks) docker exec "$host" systemctl is-active --quiet tailscaled-socks || a=fail ;;
      reality-ingress)
        for u in xray caddy-ingress ingress-guard; do docker exec "$host" systemctl is-active --quiet "$u" || a=fail; done
        [ "$a" = fail ] || reality_dns01 || a=fail
        [ "$a" = fail ] || reality_grants || a=fail ;;
      ingress-agent) docker exec "$host" systemctl is-active --quiet ingress-agent || a=fail ;;
      task-runner) docker exec "$host" systemctl is-active --quiet task-runner || a=fail ;;
      route-provisioner) docker exec "$host" sh -c 'command -v bgpq4 && command -v dig' >/dev/null || a=fail ;;
      # tailguard (#392): three running services; a second apply changes nothing; the join key is in no log, no file
      # and no container setting (ps cannot show it: it was only ever in a 0600 file).
      tailguard)
        [ "$(docker exec "$host" sh -c 'cd /opt/tailguard && docker compose ps --status running --services' | sort | tr '\n' ' ')" \
          = "exit-node-tracker route-health tailguard " ] || { echo "tailguard: not all services run"; a=fail; }
        play "$r" apply2 && grep -qE 'changed=0 +unreachable=0 +failed=0' "$T/$r-apply2.log" \
          || { echo "tailguard: the second apply changed something or failed"; tail -n 25 "$T/$r-apply2.log"; a=fail; }
        if grep -qF "$k_tg" "$T/$r-check.log" "$T/$r-apply.log" "$T/$r-apply2.log" \
          || docker exec "$host" sh -c 'grep -rqF "$1" /opt/tailguard || docker inspect tailguard tailguard-exit-node-tracker | grep -qF "$1"' sh "$k_tg"; then
          echo "tailguard: the join key is in a log, a file or a container setting"; a=fail
        fi
        docker exec "$host" sh -c 'ls /opt/tailguard/run' | grep -q '^authkey' && { echo "tailguard: a key file is left"; a=fail; } ;;
    esac
  fi
  for m in check apply; do
    v=$c; [ $m = apply ] && v=$a
    case "$v" in ok|skip) continue ;; esac
    # The failed task first: the last lines are often the cleanup of an always block after it.
    { echo "---- $r $m (failed tasks)"; grep -E '^(fatal|failed): ' "$T/$r-$m.log" | cut -c1-2000 || :
      echo "---- $r $m (last 25 lines)"; tail -n 25 "$T/$r-$m.log"; }
    # tailguard: the cause is in its container log, which the task message only points to.
    if [ "$r" = tailguard ] && [ "$m" = apply ]; then
      echo "---- tailguard containers and logs"
      docker exec "$host" sh -c 'cd /opt/tailguard 2>/dev/null && docker compose ps -a; docker logs --tail 40 tailguard 2>&1' \
        | grep -vF "$k_tg" || :
    fi
  done
  echo "RESULT $os $r check=$c apply=$a"
  case "$c$a" in okok|okskip) ;; *) fails=$((fails + 1)) ;; esac

done
# BRIDGE=1: the host joined with no exit routes (headscale lists no 0.0.0.0/0 or ::/0 for it).
if [ "${BRIDGE:-}" = 1 ] && printf ' %s ' "${roles[*]}" | grep -q ' tailscale '; then
  routes="$(hx nodes list -o json | python3 -c 'import json,sys
n=[x for x in json.load(sys.stdin) if x.get("given_name","").startswith("exit-")]
print(" ".join(sorted(set(r for x in n for k in ("available_routes","approved_routes","subnet_routes") for r in (x.get(k) or [])))))')"
  case " $routes " in
    *" 0.0.0.0/0 "* | *" ::/0 "*) echo "RESULT $os bridge-no-exit-routes FAIL ($routes)"; fails=$((fails + 1)) ;;
    *) echo "RESULT $os bridge-no-exit-routes ok (routes: ${routes:-none})" ;;
  esac
fi
[ $fails = 0 ] && echo "all roles passed on $os" || { echo "$fails role(s) failed on $os"; exit 1; }
