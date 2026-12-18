# CI runs these same targets.

STACKS := bridge web

.DEFAULT_GOAL := help
.PHONY: help deps generate build run test test-unit test-e2e style lint format clean release spec

help: ## Print this target list
	@grep -hE '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) \
		| sort -t: -k1,1 \
		| awk 'BEGIN {FS = ":.*## "}; {printf "  %-18s %s\n", $$1, $$2}'

deps: ## Install every stack's tooling
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s deps || exit $$?; done

generate: ## Regenerate API code in every stack
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s generate || exit $$?; done

build: ## Compile check in every stack
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s build || exit $$?; done

run: ## Run the bridge
	$(MAKE) --no-print-directory -C bridge run

# Fastest first; exits with the last failure's status. CI runs style and lint
# as one job over every stack instead, and each other group as one job per
# stack.
TEST_GROUPS := style lint test-unit build

SEPARATOR := ========================================================================

test: ## Every gate CI enforces; every group runs even when one fails
	@status=0; \
	for group in $(TEST_GROUPS); do \
		printf '\n%s\n' "$(SEPARATOR)"; \
		printf 'TEST: %s\n' "$$group"; \
		printf '%s\n' "$(SEPARATOR)"; \
		if $(MAKE) --no-print-directory "$$group"; then \
			printf 'PASS: %s\n' "$$group"; \
		else \
			group_status=$$?; \
			status=$$group_status; \
			printf 'FAIL: %s (exit %s)\n' "$$group" "$$group_status"; \
		fi; \
	done; \
	printf '\n'; \
	if [ "$$status" -eq 0 ]; then printf 'all %s groups passed\n' "$(words $(TEST_GROUPS))"; \
	else printf 'at least one group failed; see FAIL lines above\n'; fi; \
	exit $$status

test-unit: ## Unit suites in every stack
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s test-unit || exit $$?; done
	scripts/release-notes-test.sh

# Not part of `make test` or CI: it builds a server from the checkout SERVER
# names and runs the bridge against it.
test-e2e: ## End-to-end test against a server checkout: make test-e2e SERVER=<path>
	cd bridge && SERVER="$(abspath $(SERVER))" go test -tags e2e -count=1 -timeout 10m -v ./e2e

style: ## Formatter checks in every stack
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s style || exit $$?; done

format: ## Formatters in place (the fix for `make style`)
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s format || exit $$?; done

lint: ## Linters in every stack
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s lint || exit $$?; done

clean: ## Remove build products
	@for s in $(STACKS); do $(MAKE) --no-print-directory -C $$s clean || exit $$?; done

# The server release whose API the bridge's client is written against.
spec: ## Pin the server's OpenAPI spec of release VERSION into bridge/internal/rabbitears/openapi.yaml
	@test -n "$(VERSION)" || { echo "usage: make spec VERSION=<server version>" >&2; exit 1; }
	mkdir -p bridge/internal/rabbitears
	curl -fsSL -o bridge/internal/rabbitears/openapi.yaml \
		https://raw.githubusercontent.com/rabbitears-media/server/v$(VERSION)/server/api/openapi.yaml

release: ## Tag origin/main v<version> once CI is green there, and push the tag
	scripts/cut-release.sh --yes
