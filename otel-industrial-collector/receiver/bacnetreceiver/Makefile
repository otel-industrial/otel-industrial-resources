.PHONY: build test lint simulate run clean generate tidy help interop interop-images

BINARY        := otelcol-bacnet
SIMULATOR     := simulator
BUILDER_CFG   := builder-config.yaml
COLLECTOR_CFG := config.yaml
TOOLS_MOD     := ../../internal/tools/go.mod
MDATAGEN      := go tool -modfile=$(TOOLS_MOD) go.opentelemetry.io/collector/cmd/mdatagen

# Interop peers, built from upstream source by the Dockerfiles in
# testdata/interop. DOCKER can be any Docker-compatible CLI. DOCKER_BUILD is
# the build command; CI sets it to a buildx build with a layer cache.
DOCKER             ?= docker
DOCKER_BUILD       ?= $(DOCKER) build
INTEROP_READY_SECS := 60
INTEROP_PEERS      := bacnet-stack=127.0.0.1:47901,bacpypes3=127.0.0.1:47902,ulbios=127.0.0.1:47903,simulator=127.0.0.1:47904

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2}'

build: ## Build the custom OTel Collector binary
	builder --config $(BUILDER_CFG)

test: ## Run all tests
	go test ./...

generate: ## Regenerate mdatagen code and docs from metadata.yaml (pinned in internal/tools)
	$(MDATAGEN) metadata.yaml

lint: ## Run linter (requires golangci-lint)
	golangci-lint run ./...

simulate: ## Build and run the BACnet/IP simulator on localhost:47808
	go build -o $(SIMULATOR) ./cmd/simulator/
	./$(SIMULATOR) -addr 127.0.0.1:47808

interop-images: ## Build the interop peer images (needs Docker)
	$(DOCKER_BUILD) --target runtime -t localhost/bacnet-interop-bacnet-stack testdata/interop/bacnet-stack
	$(DOCKER_BUILD) -t localhost/bacnet-interop-bacpypes3 testdata/interop/bacpypes3
	$(DOCKER_BUILD) -t localhost/bacnet-interop-ulbios testdata/interop/ulbios

# One shell, so the trap removes the containers and stops the simulator
# however the run ends. Every peer prints a JSON ready line on stdout once
# its UDP socket is bound; the loop waits for all four instead of sleeping.
# The test output is checked for library log lines, which must never reach
# stdout.
interop: interop-images ## Run the interop tests against bacnet-stack, BACpypes3, ulbios and the simulator (needs Docker)
	go build -o $(SIMULATOR) ./cmd/simulator/
	@set -u; \
	containers="bacnet-interop-bacnet-stack bacnet-interop-bacpypes3 bacnet-interop-ulbios"; \
	cleanup() { \
		$(DOCKER) rm -f $$containers >/dev/null 2>&1; \
		if [ -f .simulator.pid ]; then kill "$$(cat .simulator.pid)" 2>/dev/null; rm -f .simulator.pid; fi; \
	}; \
	trap cleanup EXIT; trap 'exit 130' INT TERM; \
	cleanup; \
	./$(SIMULATOR) -addr 127.0.0.1:47904 > .simulator.log 2>&1 & echo $$! > .simulator.pid; \
	$(DOCKER) run -d --rm --name bacnet-interop-bacnet-stack -p 127.0.0.1:47901:47808/udp localhost/bacnet-interop-bacnet-stack >/dev/null || exit 1; \
	$(DOCKER) run -d --rm --name bacnet-interop-bacpypes3 -p 127.0.0.1:47902:47808/udp localhost/bacnet-interop-bacpypes3 >/dev/null || exit 1; \
	$(DOCKER) run -d --rm --name bacnet-interop-ulbios -p 127.0.0.1:47903:47808/udp localhost/bacnet-interop-ulbios >/dev/null || exit 1; \
	for c in $$containers simulator; do \
		n=0; \
		while :; do \
			if [ "$$c" = simulator ]; then out=$$(cat .simulator.log); else out=$$($(DOCKER) logs "$$c" 2>/dev/null); fi; \
			echo "$$out" | grep -q '"event":"ready"' && break; \
			n=$$((n + 1)); \
			if [ "$$n" -gt $(INTEROP_READY_SECS) ]; then echo "$$c not ready after $(INTEROP_READY_SECS)s:"; echo "$$out"; exit 1; fi; \
			sleep 1; \
		done; \
		echo "$$c ready"; \
	done; \
	status=0; \
	BACNET_INTEROP_PEERS=$(INTEROP_PEERS) go test -tags interop -count=1 -run TestInterop -v ./... > interop.log 2>&1 || status=$$?; \
	cat interop.log; \
	if grep -q 'level=' interop.log; then echo "library log lines reached the test output"; exit 1; fi; \
	exit $$status

run: ## Run the OTel Collector (requires build first)
	./bin/$(BINARY) --config $(COLLECTOR_CFG)

clean: ## Remove build artifacts
	rm -f $(SIMULATOR) .simulator.log interop.log
	rm -rf bin/

tidy: ## Tidy go modules
	go mod tidy
