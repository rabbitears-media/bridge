# Node comes from the PATH (nvm users: select an LTS first).
.DEFAULT_GOAL := help
.PHONY: help deps generate build test-unit style lint format clean

help: ## Print this target list
	@grep -hE '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-18s %s\n", $$1, $$2}'

deps: ## Install npm packages from the lockfile, generate the API types
	npm ci
	$(MAKE) --no-print-directory generate

generate: ## Regenerate src/schema.gen.ts from the bridge's OpenAPI spec
	npm run generate

# The bridge's build runs this one where only the bridge's deps ran.
node_modules: package-lock.json
	npm ci

build: node_modules ## Bundle the admin module into dist/admin.js
	npm run build

test-unit: ## Vitest in jsdom
	npm run unit

style: ## Prettier in checking mode
	npm run style

format: ## Prettier in place
	npm run format

lint: ## API types drift against the spec, ESLint, then type checking; cheapest first
	npm run -s drift
	npm run lint
	npm run typecheck

clean: ## Remove build products and node_modules
	rm -rf dist build node_modules
