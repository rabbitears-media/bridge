.DEFAULT_GOAL := help
.PHONY: help deps generate build dist run test-unit style format lint drift clean

PORT ?= 8478

help: ## Print this target list
	@grep -hE '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-18s %s\n", $$1, $$2}'

# Local and CI lint with this release, built here from source by the local
# Go toolchain, whatever golangci-lint is on the PATH.
GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := build/tools/golangci-lint-$(GOLANGCI_LINT_VERSION)

deps: ## Download Go modules, generate API code
	go mod download
	$(MAKE) --no-print-directory generate

$(GOLANGCI_LINT):
	GOBIN="$(CURDIR)/build/tools" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	mv build/tools/golangci-lint $@

generate: ## Regenerate api/api.gen.go from api/openapi.yaml
	go generate ./api

# The version is the major.minor scripts/cut-release.sh holds and the commit
# count; `go run` and the tests state "dev". A shallow clone counts too few
# commits, which release.yaml's full checkout avoids.
MAJOR_MINOR := $(shell sed -n 's/^MAJOR_MINOR=//p' ../scripts/cut-release.sh)
VERSION ?= $(MAJOR_MINOR).$(shell git rev-list --count HEAD 2>/dev/null || echo 0)
LDFLAGS := -X main.version=$(VERSION)

# Regenerating first means the handlers only compile if they implement the
# spec as it stands. The admin module rides in the binary; a plain `go build`
# embeds whatever the last `make build` left, or nothing.
build: generate ## Generate from the spec, build the admin module into the binary, compile into build/
	$(MAKE) --no-print-directory -C ../web build
	rsync -a --delete --exclude .gitignore ../web/dist/ internal/webui/site/
	go build -ldflags "$(LDFLAGS)" -o build/rabbit-ears-bridge ./cmd/rabbit-ears-bridge

DIST_PLATFORMS := darwin/arm64 linux/amd64 linux/arm64

# Without cgo every platform builds on any host.
dist: build ## Release archives into build/dist/
	rm -rf build/dist build/stage
	mkdir -p build/dist
	@set -e; for p in $(DIST_PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; name=rabbit-ears-bridge-v$(VERSION)-$$os-$$arch; \
		mkdir -p build/stage/$$name; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags='-s -w $(LDFLAGS)' -o build/stage/$$name/rabbit-ears-bridge ./cmd/rabbit-ears-bridge; \
		cp ../LICENSE build/stage/$$name/; \
		COPYFILE_DISABLE=1 tar -C build/stage -czf build/dist/$$name.tar.gz $$name; \
		echo "build/dist/$$name.tar.gz"; \
	done
	cd build/dist && shasum -a 256 *.tar.gz > SHA256SUMS

run: ## Run the bridge on PORT (default 8478)
	RABBIT_EARS_BRIDGE_PORT=$(PORT) go run ./cmd/rabbit-ears-bridge

test-unit: ## go test
	go test -timeout 10m ./...

style: ## gofmt in checking mode
	@out="$$(gofmt -l .)"; [ -z "$$out" ] || { echo "gofmt needed:"; echo "$$out"; exit 1; }

format: ## gofmt in place
	gofmt -w .

# GOOS reaches the files only the other system builds.
lint: drift $(GOLANGCI_LINT) ## golangci-lint for each supported system, and spec drift
	@for os in linux darwin; do \
		echo "golangci-lint ($$os)"; GOOS=$$os $(GOLANGCI_LINT) run ./... || exit 1; \
	done

drift: ## Fail if api/api.gen.go is stale against api/openapi.yaml
	@tmp="$$(mktemp -d)"; trap 'rm -rf "$$tmp"' EXIT; \
	sed "s|^output:.*|output: $$tmp/api.gen.go|" api/oapi-codegen.yaml > "$$tmp/config.yaml" && \
	(cd api && go tool oapi-codegen -config "$$tmp/config.yaml" openapi.yaml) && \
	cmp -s "$$tmp/api.gen.go" api/api.gen.go || { echo "api/api.gen.go is stale; run make generate" >&2; exit 1; }

clean: ## Remove build products and the embedded admin module
	rm -rf build
	find internal/webui/site -mindepth 1 ! -name .gitignore -delete
