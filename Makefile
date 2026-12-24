# Everyday commands. Each target prints what it runs, so you can copy a step
# when make is not available (for example on Windows without WSL).
#
#   make dev            Run the demo site (the Journal starter) on SQLite
#   make dev-admin      Same, with the admin served by Vite and hot reload
#   make dev-reference  Run the reference app in app/ that the tests use
#   make check          Run what CI runs: lint, build and tests on SQLite
#   make test-postgres  Run the tests on PostgreSQL in Docker
#   make test-e2e       Run the admin's browser tests (axe, keyboard) in Chromium
#   make starters       Install each starter from this checkout and check it
#   make journal-themes Check the Journal's themes in Chromium (axe, page weights)
#   make studio-themes  Check Studio's themes in Chromium (axe, page weights)
#   make fernhallow-check Check Fernhallow House in Chromium (axe, page weights)
#   make help           List every target

GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
# The database the PostgreSQL tests use. Give your own to use a server that is
# already running (then Compose is not started), and a different database name
# for each run you start side by side:
#   make test-postgres POSTGRES_TEST_URL='postgres://pannier:pannier@127.0.0.1:55432/pannier_test_mine?sslmode=disable'
POSTGRES_TEST_URL ?= postgres://pannier:pannier@127.0.0.1:5432/pannier_test?sslmode=disable
# The starter sites under starters/ (ADR 0037), each its own module.
STARTERS := journal studio fernhallow
# The site `make dev` runs: the Journal, a complete site with real content.
DEMO := starters/journal

.DEFAULT_GOAL := help

.PHONY: help
help: ## List the targets
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  \033[1m%-15s\033[0m %s\n", $$1, $$2}'

admin/node_modules: admin/package-lock.json
	cd admin && npm ci
	@touch admin/node_modules

.PHONY: admin
admin: admin/node_modules ## Build the admin interface into admin/dist
	cd admin && npm run build

app/.env:
	cd app && go run . key:generate

.PHONY: setup
setup: admin ## Build the admin, then create the demo's .env, migrate and seed it
	cd $(DEMO) && $(MAKE) setup

.PHONY: dev
dev: admin ## Run the demo site (the Journal) on http://localhost:8000 with SQLite
	cd $(DEMO) && $(MAKE) dev

.PHONY: dev-admin
dev-admin: admin/node_modules ## Run the demo with the admin on a Vite dev server (hot reload)
	cd $(DEMO) && $(MAKE) .env
	cd admin && npx vp dev & \
	cd $(DEMO) && PANNIER_ADMIN_DEV_URL=http://localhost:5173 go run .

.PHONY: setup-reference
setup-reference: admin app/.env ## Create app/.env, migrate and seed the reference app the tests use
	cd app && go run . migrate
	cd app && go run . pannier:migrate
	cd app && go run . db:seed

.PHONY: dev-reference
dev-reference: setup-reference ## Run the reference app in app/ on http://localhost:8000
	cd app && go run .

.PHONY: build
build: admin ## Build the binary into bin/pannier
	cd app && CGO_ENABLED=0 go build -trimpath -o ../bin/pannier .

.PHONY: generate
generate: ## Write the OpenAPI document and TypeScript types into app/generated
	cd app && go run . pannier:generate

.PHONY: test
test: ## Run the Go tests on SQLite
	go test ./...
	cd app && go test ./...
	for s in $(STARTERS); do (cd starters/$$s && go test ./...) || exit 1; done

.PHONY: test-e2e
test-e2e: admin ## Run the admin's browser tests: axe and keyboard checks in Chromium (docs/accessibility.md)
	cd admin && npx playwright install --only-shell chromium
	cd admin && npm run test:e2e

.PHONY: starters
starters: ## Install each starter from this checkout with pannier-new, then build, test, seed and serve it
	for s in $(STARTERS); do scripts/check-starter.sh $$s || exit 1; done

.PHONY: images
images: ## Build each starter's container image from this checkout and try it as a host would (Docker)
	for s in $(STARTERS); do scripts/check-image.sh $$s || exit 1; done

.PHONY: try-image
try-image: ## Build the image for trying Pannier from this checkout, as pannier:try, and try it (Docker)
	scripts/try-image.sh

.PHONY: release-prepare
release-prepare: ## Start a release: CHANGELOG's Unreleased becomes VERSION (make release-prepare VERSION=v0.1.0)
	scripts/release.sh --prepare '$(VERSION)'

.PHONY: release
release: ## Tag VERSION and every starter on main, never pushing (make release VERSION=v0.1.0 [DRY_RUN=1])
	scripts/release.sh $(if $(DRY_RUN),--dry-run) '$(VERSION)'

.PHONY: journal-themes
journal-themes: ## Check the Journal's themes in Chromium: axe on every page at 390 and 1440 px, light and dark, and page weights
	scripts/journal-themes.sh

.PHONY: studio-themes
studio-themes: ## Check Studio's themes in Chromium: axe on every page at 390 and 1440 px, light and dark, and page weights
	scripts/studio-themes.sh

.PHONY: fernhallow-check
fernhallow-check: ## Check Fernhallow House in Chromium: axe on every page and booking step at 390 and 1440 px, and page weights
	scripts/fernhallow-check.sh

# A test that waits this long for a lock is stuck behind another's: it fails
# with "canceling statement due to lock timeout" rather than time out.
test-postgres: export PGOPTIONS ?= -c lock_timeout=20s
.PHONY: test-postgres
test-postgres: ## Run the Go tests on PostgreSQL (Compose db, or POSTGRES_TEST_URL's server)
ifeq ($(origin POSTGRES_TEST_URL),file)
	docker compose up -d --wait db
endif
	go run ./internal/testdb/createdb '$(POSTGRES_TEST_URL)'
	PANNIER_TEST_DATABASE_URL='$(POSTGRES_TEST_URL)' go test -p 1 -count=1 ./...
	cd app && PANNIER_TEST_DATABASE_URL='$(POSTGRES_TEST_URL)' go test -p 1 -count=1 ./...
	for s in $(STARTERS); do (cd starters/$$s && PANNIER_TEST_DATABASE_URL='$(POSTGRES_TEST_URL)' go test -p 1 -count=1 ./...) || exit 1; done

.PHONY: drop-test-postgres
drop-test-postgres: ## Drop the PostgreSQL test database named by POSTGRES_TEST_URL
	go run ./internal/testdb/createdb -drop '$(POSTGRES_TEST_URL)'

.PHONY: update-golden
update-golden: ## Rewrite generator golden files after an intended change
	go test ./internal/openapi ./internal/tsgen ./internal/gogen ./internal/publicapi ./seo -update
	go test . -run TestSEOHeadGolden -update
	@# The agents' tool list, as MCP clients see it (ADR 0039).
	go test ./tests -run TestAgentToolsListAndDescribe -update
	go test ./internal/mailer -run TestSMTPCredentialsAreHidden -update
	@# The English of the server's messages for the admin's catalogues, and
	@# the browser's plural rules that Go's must match (ADR 0036).
	go test ./i18n -run TestServerCatalogue -update
	cd admin && node scripts/plurals.mjs
	@# How Intl writes dates and numbers, which the server's messages use.
	cd admin && node scripts/formats.mjs

.PHONY: lint
lint: admin/node_modules ## Check formatting, vet and lint Go and TypeScript
	@# Only the repository's own files: agents' worktrees live under .claude/.
	@test -z "$$(gofmt -l $$(git ls-files -co --exclude-standard '*.go'))" || (echo "These files need gofmt:"; gofmt -l $$(git ls-files -co --exclude-standard '*.go'); exit 1)
	go vet ./...
	cd app && go vet ./...
	for s in $(STARTERS); do (cd starters/$$s && go vet ./...) || exit 1; done
	$(GOLANGCI_LINT) run ./...
	cd app && $(GOLANGCI_LINT) run --config ../.golangci.yml ./...
	for s in $(STARTERS); do (cd starters/$$s && $(GOLANGCI_LINT) run --config ../../.golangci.yml ./...) || exit 1; done
	cd admin && npm run check
	cd admin && npm run types:check
	cd admin && npm run i18n:check
	cd admin && npm run contrast:check

.PHONY: check
check: lint admin test starters ## Run what CI runs (on SQLite)
	cd app && go build -o /dev/null .

.PHONY: docker
docker: ## Build the Docker image
	docker build -t pannier:dev .

.PHONY: clean
clean: ## Remove build output and the local SQLite database
	rm -rf bin app/storage/pannier.sqlite*
