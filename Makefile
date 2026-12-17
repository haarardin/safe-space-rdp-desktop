# Safe Space RDP Desktop — lifecycle, build and verification.
SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.ONESHELL:
.NOTPARALLEL:
.DEFAULT_GOAL := help

ROOT := $(abspath $(dir $(lastword $(MAKEFILE_LIST))))
SERVICE ?= safe-space-rdp-desktop
CHECK_MODE ?=
export SERVICE CHECK_MODE

.PHONY: help build build-desktop build-egress vpn-build password network-ensure \
        up down rdp-restart egress egress-direct egress-vpn egress-split egress-offline \
        vpn-on vpn-off vpn-status shell logs status fingerprint check check-vpn test

help: ## Show available targets
	@printf '%s\n' 'Safe Space RDP Desktop' '' 'Usage: make <target>' ''
	awk 'BEGIN {FS = ":.*## "} /^[a-z][a-z-]+:.*## / {printf "  %-20s %s\n", $$1, $$2}' "$(ROOT)/Makefile"
	printf '\n%s\n' 'Configuration: copy config.example.sh to config.sh.' 'Logs: make logs SERVICE=safe-space-vpn'

build: build-desktop build-egress ## Build desktop and filtering proxy

build-desktop: ## Build Debian workstation with configured APT packages
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	podman build --http-proxy=false -t "$$IMAGE" .

build-egress: ## Build Go filtering proxy
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	podman build --http-proxy=false -t "$$PROXY_IMAGE" egress

vpn-build: ## Build the configured bundled VPN provider
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	[[ "$$VPN_PROVIDER" == amnezia ]] || die "Build custom provider separately"
	podman build --http-proxy=false -t "$$VPN_IMAGE" vpn/amnezia

password: ## Set the RDP password interactively
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/desktop.sh
	password

network-ensure: ## Create or validate the internal network
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	network

up: ## Recreate desktop, configured egress and local RDP relay
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/desktop.sh
	source scripts/egress.sh
	mode=$$(effective_egress_mode "$$EGRESS_MODE")
	desktop_prepare
	trap 'rc=$$?; trap - EXIT; if (( rc != 0 )); then stop_relay; (remove "$$NAME") || true; egress_shutdown || echo "WARNING: rollback incomplete" >&2; fi; exit "$$rc"' EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	egress "$$mode"
	desktop_start
	relay || die "RDP relay startup failed"
	trap - EXIT INT TERM
	echo "Remmina RDP: $$RDP_BIND_ADDRESS:$$RDP_PORT, user dev"
	if [[ "$$mode" == vpn || "$$mode" == split ]]; then
	    generation=$$(vpn_generation) || die "VPN components unavailable"
	    unlock_lifecycle
	    vpn_probe "$$mode" "$$generation"
	else
	    unlock_lifecycle
	fi

down: ## Stop relay and remove runtime containers; keep all data
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/desktop.sh
	source scripts/egress.sh
	failed=0
	egress_shutdown || failed=1
	stop_relay
	(remove "$$NAME") || failed=1
	[[ $$failed == 0 ]] || die "Shutdown incomplete; inspect Podman logs"

rdp-restart: ## Reload RDP bind address and CIDR list (disconnects active RDP)
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/desktop.sh
	running "$$NAME" || die "Run make up first"
	relay

egress: ## Apply configured egress and routing lists without restarting desktop
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/egress.sh
	mode=$$(effective_egress_mode "$$EGRESS_MODE")
	egress "$$mode"
	if [[ "$$mode" == vpn || "$$mode" == split ]]; then
	    generation=$$(vpn_generation) || die "VPN components unavailable"
	    unlock_lifecycle
	    vpn_probe "$$mode" "$$generation"
	fi

egress-direct: ## Switch to filtered direct internet
egress-vpn: ## Enable VPN, automatically selecting full or split routing from lists
egress-split: ## Alias for list-driven VPN (full VPN if both lists empty)
egress-offline: ## Disable external egress

egress-direct egress-vpn egress-split egress-offline:
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/egress.sh
	mode=$$(effective_egress_mode "$(patsubst egress-%,%,$@)")
	egress "$$mode"
	if [[ "$$mode" == split || "$$mode" == vpn ]] && running "$$NAME"; then
	    generation=$$(vpn_generation) || die "VPN components unavailable"
	    unlock_lifecycle
	    vpn_probe "$$mode" "$$generation"
	fi

vpn-on: ## Enable configured split VPN or full VPN from host; keep desktop/RDP running
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/egress.sh
	running "$$NAME" || die "Run make up first"
	mode=$$(effective_egress_mode vpn)
	egress "$$mode"
	generation=$$(vpn_generation) || die "VPN components unavailable"
	unlock_lifecycle
	vpn_probe "$$mode" "$$generation"

vpn-off: ## Disconnect VPN and disable internet; keep desktop/RDP running
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/egress.sh
	egress offline

vpn-status: ## Show VPN topology and test actual HTTPS connectivity
	source "$(ROOT)/scripts/common.sh"
	source scripts/egress.sh
	vpn_status

shell: ## Open a shell as the unprivileged desktop user
	source "$(ROOT)/scripts/common.sh"
	podman exec -it --user dev --env HOME=/home/dev "$$NAME" bash -l

logs: ## Follow logs (override SERVICE to inspect proxy or VPN)
	source "$(ROOT)/scripts/common.sh"
	podman logs -f "$$SERVICE"

status: ## Show runtime containers and local relay
	source "$(ROOT)/scripts/common.sh"
	podman ps -a --filter 'name=safe-space'
	systemctl --user status "$$RELAY" --no-pager || true

fingerprint: ## Print the RDP TLS certificate fingerprint
	source "$(ROOT)/scripts/common.sh"
	podman exec "$$NAME" openssl x509 -in /run/xrdp/safe-space.crt -noout -fingerprint -sha256

check: ## Run live desktop and network smoke tests
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	source scripts/egress.sh
	mode="$$CHECK_MODE"
	if [[ -z "$$mode" ]]; then mode=$$(effective_egress_mode "$$EGRESS_MODE"); fi
	if [[ "$$mode" == split ]]; then validate_split_runtime; fi
	bash tests/smoke.sh "$$RDP_PORT" "$$NETWORK" "$$PROXY_IP" "$$mode" "$$TRANSIT" "$$UPLINK" "$$VPN_UPLINK" "$$RDP_BIND_ADDRESS" "$${RDP_ALLOWED_CIDRS[@]}"

check-vpn: ## Interrupt VPN and verify no fallback; restart adapter after test
	source "$(ROOT)/scripts/common.sh"
	lock_lifecycle
	bash tests/vpn-failure.sh "$$PROXY_IP" "$$NETWORK" "$$TRANSIT" "$$UPLINK" "$$VPN_UPLINK"

test: ## Run static and loopback tests without Podman, external VPN or RDP
	cd "$(ROOT)"
	for f in config.example.sh scripts/*.sh container/*.sh tests/*.sh; do bash -n "$$f"; done
	python3 -m unittest discover -s tests -p 'test_*.py'
	cd egress
	go test -race ./...
	go vet ./...
	cd ../vpn/amnezia
	go test -mod=readonly -race ./...
	go vet -mod=readonly ./...
