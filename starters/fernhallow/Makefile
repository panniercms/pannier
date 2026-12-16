.DEFAULT_GOAL := help

.PHONY: help
help: ## List the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

.env:
	cp .env.example .env
	go run . key:generate

.PHONY: setup
setup: .env ## Create the tables and load the demo content (prints the admin password once)
	go run . migrate
	go run . pannier:migrate -n
	go run . db:seed

.PHONY: dev
dev: setup ## Set up, then serve the site on http://localhost:8000 (admin at /admin)
	go run .

.PHONY: test
test: ## Run the tests
	go vet ./...
	go test ./...

.PHONY: types
types: ## Write content/types_gen.go again after changing a collection
	go run . pannier:generate --go content/types_gen.go
