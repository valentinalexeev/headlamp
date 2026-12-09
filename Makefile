# Developer targets for the headlamp core repo. Site operations (terraform, ansible, deploys) live in
# YOUR private repo: see examples/private-repo/ and CLAUDE.md.
.PHONY: test-sh bats-init test-control-host-gcp test-exit-node-gcp test-gateway-controller test-gateway-controller-e2e test-ssh-ca test-ssh-ca-e2e test-fleet-run test-fleet-check test-tailguard check-compat test-check-compat test-fly-snapshot test-site-mk release-preflight check-feature-defaults test-feature-defaults hooks test-tf-run test-check-denylist test-exit-node-state test-exit-node-health test-headscale-policy test-headscale-policy-e2e test-bridge-policy-e2e test-policy-apply-e2e test-serve-e2e test-serve-acme-e2e test-tailnet-dns-e2e test-tailnet-dns-go-e2e test-funnel-tls-e2e test-edge-ddns-e2e test-exit-node-key-e2e test-relogin-e2e test-pathcheck-e2e test-hysteria-e2e test-tailnet-access-e2e test-oidc-e2e test-ingress-agent test-ansible-roles test-ansible-os check-tailscale-pins test-tailscale-pins check-headscale-pin test-headscale-pin test-route-approval test-compose-control test-compose-env test-profile-clients test-control-host-aws test-runtime-config lint test-ssm-state-e2e test-ssm-state-vm-e2e \
  test-tasks-cli test-bridge-selection test-task-runner test-node-control test-headscale-tag-node test-release test-node-control-scripts test-route-provisioner test-selectel-wrapper test-manual-style check-manuals check-vendored

hooks:
	@git config core.hooksPath .githooks

test-tf-run: bats-init
	$(BATS) test/scripts/tf-run.bats

test-check-denylist: bats-init
	$(BATS) test/scripts/check-denylist.bats

test-exit-node-state: bats-init
	$(BATS) test/scripts/exit-node-state.bats
	$(BATS) test/scripts/exit-node-health.bats
	$(BATS) test/scripts/fleet-check.bats

# #300: an interface change must change the compatibility matrix of node-control.
check-compat:
	scripts/check-compat.sh $(or $(BASE),origin/main)

test-check-compat: bats-init
	$(BATS) test/scripts/check-compat.bats

# #195: scripts/fleet-check.sh with a fake curl (no network).
# #391: the tailguard image (built from this checkout, tailscale at the pin) and its exit-node tracker. Needs docker.
test-tailguard: bats-init
	cd apps/tailguard && go vet ./... && go test -count=1 ./...
	docker build -q --build-arg TSVERSION="$$(cat TAILSCALE_VERSION)" -t headlamp-test/tailguard apps/tailguard >/dev/null
	TAILGUARD_IMAGE=headlamp-test/tailguard $(BATS) test/scripts/tailguard.bats

test-fleet-check: bats-init
	$(BATS) test/scripts/fleet-check.bats

# ADR 0004 (#368): every bats test of the shell scripts. bats-core, bats-support and bats-assert are pinned
# git submodules under test/bats; a target that runs bats checks them out first (CI checks out no submodules).
BATS := test/bats/bats-core/bin/bats
.PHONY: test-sh bats-init
bats-init:
	@[ -x $(BATS) ] && [ -f test/bats/bats-assert/load.bash ] || git submodule update --init test/bats

test-sh: bats-init
	$(BATS) --recursive test/scripts

# #196: apps/exit-node/health.sh with fakes (no network).
test-exit-node-health: bats-init
	$(BATS) test/scripts/exit-node-health.bats

# needs docker: the images read site config mounted at runtime (#97). IMAGE=headscale|exit-node|all
test-runtime-config: bats-init
	RUNTIME_CONFIG_IMAGES="$(if $(filter-out all,$(IMAGE)),$(IMAGE),headscale exit-node)" $(BATS) test/scripts/runtime-config.bats

# The console CLI clients: the policy client, and the bridge selection pull command (#314), which CI runs through this
# target.
test-headscale-policy: test-bridge-selection bats-init
	$(BATS) test/scripts/headscale-policy.bats

test-bridge-selection: bats-init
	$(BATS) test/scripts/bridge-selection.bats

# The reachability gate of the route-provisioner role's split-routes script, with fakes for dig, bgpq4 and tailscale.
test-route-provisioner: bats-init
	$(BATS) test/scripts/route-provisioner.bats

# The exit-node-vm/selectel wrapper keeps the state of the old module (moved blocks), with terraform test and its
# mock provider. Needs terraform and the provider registry.
test-selectel-wrapper: bats-init
	SELECTEL_WRAPPER_TF=1 $(BATS) test/scripts/selectel-wrapper.bats

test-headscale-tag-node: bats-init
	$(BATS) test/scripts/headscale-tag-node.bats

test-tasks-cli: bats-init
	$(BATS) test/scripts/tasks.bats

test-ingress-agent:
	cd apps/ingress-agent && go vet ./... && go test -race -count=1 ./...

# Role checks that run real ansible against the real tree (#144). Every role test script under tests/ runs.
# The role tests with real ansible on this machine: the bats files (ADR 0004), then the role scripts not moved yet.
test-ansible-roles: bats-init
	$(BATS) test/scripts/ansible-ingress-agent.bats test/scripts/ansible-ssh-ca.bats
	@set -e; for t in ansible/roles/*/tests/*.sh; do echo "== $$t"; bash "$$t"; done

# OS matrix (#170): every role in check mode, then a real apply, in a throwaway systemd container for one target image.
# IMAGE=ubuntu-minimal|ubuntu-server|debian13 (default: all three). ROLES limits the roles; APPLY limits the real apply.
ANSIBLE_OS_IMAGES ?= ubuntu-minimal ubuntu-server debian13
test-ansible-os:
	@set -e; for i in $(or $(IMAGE),$(ANSIBLE_OS_IMAGES)); do echo "== $$i"; APPLY="$(APPLY)" scripts/test/ansible-os/run.sh $$i $(ROLES); done

check-tailscale-pins:
	scripts/check-tailscale-pins.sh

test-tailscale-pins: bats-init
	$(BATS) test/scripts/tailscale-pins.bats

check-headscale-pin:
	scripts/check-headscale-pin.sh

# #429: vendored third-party files (the policy map's Cytoscape.js) are the pinned release, by version and SHA-256.
check-vendored:
	scripts/check-vendored.sh

test-headscale-pin: bats-init
	$(BATS) test/scripts/headscale-pin.bats

# Route approval by policy (autoApprovers) with real tailscale clients on the pinned headscale; needs docker.
# FROM=<image> first builds the state on that image, then upgrades in place to the pinned one.
test-route-approval:
	sh scripts/test/route-approval/e2e-docker.sh $(if $(FROM),$(FROM) ghcr.io/juanfont/headscale:$$(tr -d '[:space:]' < HEADSCALE_VERSION))

test-task-runner:
	cd apps/task-runner && go vet ./... && go test -race -count=1 ./...

test-release: bats-init
	$(BATS) test/scripts/release.bats

# The node-control operator scripts (enroll-backup, profile-canary, measure-memory) with a fake fly, sops and HTTP
# servers on 127.0.0.1. Needs age, jq and python3.
test-node-control-scripts: bats-init
	$(BATS) test/scripts/node-control-enroll-backup.bats test/scripts/node-control-measure-memory.bats \
	  test/scripts/node-control-profile-canary.bats

test-manual-style: bats-init
	$(BATS) test/scripts/manual-style.bats

# Checks every manual, or only those changed since a ref: make check-manuals BASE=origin/main
check-manuals:
	@./scripts/list-manuals.sh $(BASE) | xargs ./scripts/check-manual-style.py

test-node-control:
	cd apps/node-control && go vet ./... && go test -race -count=1 ./...

# on demand (#259): the bridge rules of the example policy on real headscale and tailscale, with and without
# autogroup:internet. Needs docker and jq.
test-bridge-policy-e2e:
	sh scripts/test/bridge-policy/e2e-docker.sh

# on demand (#261): examples/compose/control/scripts/policy-apply.sh with a real headscale in compose. Needs docker.
test-policy-apply-e2e:
	sh scripts/test/policy-apply/e2e-docker.sh

# on demand: needs docker and a headscale image (see the script)
test-headscale-policy-e2e:
	sh scripts/test/headscale-policy/e2e-docker.sh

# On demand: serve (#117) against a real headscale in docker (split DNS to node-control, HTTPS through sidecars).
test-serve-e2e:
	sh scripts/test/serve/e2e-docker.sh

# On demand (#334): serve certificates from an ACME CA. Pebble checks DNS-01 that node-control writes into a test DNS
# server over RFC 2136; a tailnet client sees a chain to the Pebble root on the serve names.
test-serve-acme-e2e:
	sh scripts/test/serve/e2e-acme-docker.sh

# On demand (#286): node-control writes its DNS records into the headscale extra_records_path file; a real headscale
# sends them to a tailscale client. Needs docker.
test-tailnet-dns-e2e:
	sh scripts/test/tailnet-dns/e2e-docker.sh

# The Go port of the same suite (ADR 0004, #382). The shell harness above stays until this one has run on CI.
test-tailnet-dns-go-e2e:
	cd tests/e2e && go test ./tailnetdns -count=1 -v -timeout 20m

# On demand (#127): funnel on-demand certificates, the real edge with a test ACME server (Pebble) and funnel-ingress.
test-funnel-tls-e2e:
	sh scripts/test/funnel-tls/e2e-docker.sh

# On demand (#384): the compose edge keeps the funnel record with dynamic_dns (rfc2136 snippet against BIND). A Go
# e2e test (ADR 0004); it needs Docker and builds Caddy with the plugins, so the first run takes some minutes.
test-edge-ddns-e2e:
	cd tests/e2e && go test ./edgeddns -count=1 -v -timeout 20m

# On demand (#394): the exit-node image logs in once with a one-time key, comes back with its state and no key, and
# waits with a clear message (no login loop) when the state is lost. A Go e2e test against a real headscale.
test-exit-node-key-e2e:
	cd tests/e2e && go test ./exitnode -count=1 -v -timeout 20m

# What a second login of a tagged node changes on the pinned headscale and tailscale (#398).
test-relogin-e2e:
	cd tests/e2e && go test ./relogin -count=1 -v -timeout 15m

# On demand (#412): the bridge path check of the ingress-agent against a real headscale (DERP, STUN), with network
# faults (nftables, iptables string match, tc, a wrong DNS answer); then node-control reads the answers. Needs
# Docker, and xt_string in the host kernel.
test-pathcheck-e2e:
	cd tests/e2e && go test ./pathcheck -count=1 -v -timeout 30m

# On demand (#110): Hysteria 2 beside VLESS Reality. Tailnet, exit node, bridge, enrolment and real clients in docker.
test-hysteria-e2e:
	sh scripts/test/hysteria/e2e-docker.sh

test-tailnet-access-e2e:
	sh scripts/test/tailnet-access/e2e-docker.sh
	sh scripts/test/tailnet-access/grants-e2e.sh

test-oidc-e2e:
	sh scripts/test/oidc/e2e-docker.sh

# On demand: examples/compose/control on the local docker (TLS edge, headscale, node-control, a client).
test-compose-control:
	sh scripts/test/compose-control/smoke-docker.sh

# On demand (#302): the env file quoting rule of the compose example, on the local docker.
test-compose-env:
	sh scripts/test/compose-control/env-quoting.sh

# On demand (#313): the profile goldens with the real clients (sing-box check, mihomo -t), on the local docker.
test-profile-clients:
	sh scripts/test/profile-clients/check-docker.sh

# Plan checks of the AWS control host module with a mocked provider (no account needed).
test-control-host-aws:
	cd terraform/modules/control-host/aws && terraform init -backend=false -input=false >/dev/null && terraform test

# #359: plan checks of the GCP control host module (mocked provider).
test-control-host-gcp:
	cd terraform/modules/control-host/gcp && terraform init -backend=false -input=false >/dev/null && terraform test

# #214: plan checks of the GCP exit node module (mocked provider) and its secret fetcher (fake metadata server).
test-exit-node-gcp:
	cd terraform/modules/exit-node-vm/gcp && terraform init -backend=false -input=false >/dev/null && terraform test
	python3 terraform/modules/exit-node-vm/gcp/tests/test_fetch_secret.py

.PHONY: check-statestore-port
check-statestore-port:
	./scripts/check-statestore-port.sh

# Before 1.0.0 a new feature is off by default (#200): no new `<name>_enabled: true` role default outside the allowlist.
check-feature-defaults:
	scripts/check-feature-defaults.sh

test-feature-defaults: bats-init
	$(BATS) test/scripts/feature-defaults.bats

# Before a tag (#192): every role in check mode, every image built, every example overlay built and its fly.toml
# process commands started (also those of the previous release). REF=<tag or commit> (default HEAD), STEPS, OS.
release-preflight:
	scripts/release-preflight.sh $(or $(REF),HEAD)

lint:
	shellcheck -S warning -x scripts/*.sh \
	  scripts/test/headscale-policy/e2e-docker.sh scripts/test/bridge-policy/e2e-docker.sh scripts/test/policy-apply/e2e-docker.sh examples/compose/control/scripts/policy-apply.sh apps/exit-node/*.sh \
	  scripts/tasks.sh scripts/release-preflight.sh scripts/deploy-fly.sh scripts/fly-snapshot.sh scripts/fleet-run.sh examples/private-repo/fly/deploy.sh scripts/test/ansible-os/run.sh scripts/test/ssm-state/e2e-docker.sh scripts/test/ssm-state/vm-e2e.sh \
	  scripts/headscale-tag-node.sh \
	  .githooks/pre-commit .githooks/commit-msg \
	  apps/tailguard/*.sh apps/headscale/*.sh scripts/check-enroll-paths.sh scripts/smoke-test.sh \
	  scripts/fleet-check.sh scripts/check-set-eu.sh scripts/check-vendored.sh \
	  scripts/check-compat.sh \
	  scripts/ssh-cert-sign.sh scripts/test/ssh-ca/e2e-docker.sh
	./scripts/check-set-eu.sh
	./scripts/check-feature-defaults.sh
	./scripts/check-enroll-paths.sh
	./scripts/check-vendored.sh
	-./scripts/check-statestore-port.sh

# Helm chart charts/tailnet-connector (#103): helm lint, helm template | kubeconform (docker images if not installed).
test-k8s-connector:
	bash scripts/test/k8s-connector/validate.sh

# The chart in kind against the pinned headscale: join, route approval by policy, a ClusterIP from the tailnet.
test-k8s-connector-e2e:
	sh scripts/test/k8s-connector/e2e-kind.sh

# #338: charts/gateway-controller static checks, and the controller in kind against the pinned headscale.
test-gateway-controller:
	bash scripts/test/gateway-controller/validate.sh
test-gateway-controller-e2e:
	sh scripts/test/gateway-controller/e2e-kind.sh

# On demand (#123): the Access page (roles and grants) against a real headscale, two tailnet users.
test-access-e2e:
	sh scripts/test/access/e2e-docker.sh

# #194: mk/site.mk and scripts/deploy-fly.sh in a throwaway site repo (fake flyctl, no network).
test-site-mk: bats-init
	$(BATS) test/scripts/site-mk.bats

# #197: a volume snapshot before each headscale deploy (fake flyctl).
test-fly-snapshot: bats-init
	$(BATS) test/scripts/fly-snapshot.bats

# #199: fleet Ansible runs that skip nodes that are down and list them as pending (real ansible, no hosts).
test-fleet-run: bats-init
	$(BATS) test/scripts/fleet-run.bats

# #213: tailscaled state in SSM keeps the node across a new instance (headscale + LocalStack).
test-ssm-state-e2e:
	bash scripts/test/ssm-state/e2e-docker.sh

# ssh-ca role: the CI signing script (fast, no hosts) and the role against a real sshd in a container.
test-ssh-ca: bats-init
	$(BATS) test/scripts/ssh-ca.bats
test-ssh-ca-e2e:
	@set -e; for b in $(or $(BASE_IMAGE),ubuntu:26.04 debian:13); do echo "== $$b"; bash scripts/test/ssh-ca/e2e-docker.sh $$b; done

# #213: the exit-node-vm/aws user data on systemd hosts: drop-in, pinned install, same node after a new host.
test-ssm-state-vm-e2e:
	bash scripts/test/ssm-state/vm-e2e.sh

# --- Go / config linting (#160) --------------------------------------------------------------
# Each tool runs natively when installed, else through its pinned docker image.
GO_APPS              := $(patsubst %/go.mod,%,$(wildcard apps/*/go.mod))
GOLANGCI_LINT_VERSION := v2.15.0
GOVULNCHECK_VERSION  := v1.9.0
LINT_BASE_REV        ?= origin/main
HADOLINT_VERSION     := v2.12.0
KUBECONFORM_VERSION  := v0.6.7
ACTIONLINT_VERSION   := 1.7.7
DOCKERFILES          := $(shell git ls-files '*Dockerfile*')
# git dir mounted into the golangci-lint container so --new-from-rev works in worktrees too
GIT_COMMON_DIR       := $(abspath $(shell git rev-parse --git-common-dir))
# govulncheck scans with the toolchain the images ship (FROM golang:1.27.4 in the Dockerfiles)
GO_VULN_TOOLCHAIN    ?= go1.27.4

# Caches of the golangci-lint container: docker volumes by default. With LINT_CACHE_DIR=<dir> (CI) they are host
# directories, so actions/cache can keep them between runs.
LINT_CACHE_MOUNTS = $(if $(LINT_CACHE_DIR),\
  -v "$(LINT_CACHE_DIR)/golangci":/root/.cache -v "$(LINT_CACHE_DIR)/gomod":/go/pkg/mod,\
  -v headlamp-golangci-cache:/root/.cache -v headlamp-gomod-cache:/go/pkg/mod)

GOLANGCI_LINT = $(if $(shell command -v golangci-lint 2>/dev/null),golangci-lint,\
  docker run --rm -v "$(CURDIR)":"$(CURDIR)" -v "$(GIT_COMMON_DIR)":"$(GIT_COMMON_DIR)" -w "$(CURDIR)/$$app" \
    $(LINT_CACHE_MOUNTS) \
    -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0='*' \
    golangci/golangci-lint:$(GOLANGCI_LINT_VERSION) golangci-lint)

.PHONY: lint-go lint-go-report vulncheck lint-config

lint-go:
	@rc=0; for app in $(GO_APPS); do echo "== golangci-lint (new since $(LINT_BASE_REV)) $$app"; \
	  (cd $$app && $(GOLANGCI_LINT) run --config ../../.golangci.yml --new-from-rev=$(LINT_BASE_REV) ./...) || rc=1; \
	done; exit $$rc

lint-go-report:
	@for app in $(GO_APPS); do echo "== golangci-lint (full report, warnings only) $$app"; \
	  (cd $$app && $(GOLANGCI_LINT) run --config ../../.golangci.yml --issues-exit-code=0 ./...) || echo "WARNING: golangci-lint failed to run in $$app"; \
	done

vulncheck:
	@rc=0; for app in $(GO_APPS); do echo "== govulncheck $$app"; \
	  if command -v govulncheck >/dev/null 2>&1; then (cd $$app && GOTOOLCHAIN=$(GO_VULN_TOOLCHAIN) govulncheck ./...) || rc=1; \
	  else (cd $$app && GOTOOLCHAIN=$(GO_VULN_TOOLCHAIN) go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...) || rc=1; fi; \
	done; exit $$rc

lint-config:
	@rc=0; echo "== actionlint"; \
	if command -v actionlint >/dev/null 2>&1; then actionlint || rc=1; \
	else docker run --rm -v "$(CURDIR)":/repo -w /repo rhysd/actionlint:$(ACTIONLINT_VERSION) -color || rc=1; fi; \
	echo "== hadolint"; \
	if command -v hadolint >/dev/null 2>&1; then hadolint --failure-threshold error $(DOCKERFILES) || rc=1; \
	else for f in $(DOCKERFILES); do echo "-- $$f"; docker run --rm -i hadolint/hadolint:$(HADOLINT_VERSION) hadolint --failure-threshold error - < $$f || rc=1; done; fi; \
	echo "== kubeconform"; \
	for c in charts/*/; do echo "-- $$c"; helm template lint $$c > /tmp/hl-kubeconform.yaml || { rc=1; continue; }; \
	  if command -v kubeconform >/dev/null 2>&1; then kubeconform -strict -summary -ignore-missing-schemas /tmp/hl-kubeconform.yaml || rc=1; \
	  else docker run --rm -i ghcr.io/yannh/kubeconform:$(KUBECONFORM_VERSION) -strict -summary -ignore-missing-schemas - < /tmp/hl-kubeconform.yaml || rc=1; fi; \
	done; exit $$rc
