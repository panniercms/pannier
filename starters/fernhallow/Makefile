.DEFAULT_GOAL := help

.PHONY: help
help: ## List the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

.env:
	cp .env.example .env
	go run . key:generate

.PHONY: port
port: .env ## Check that the site's port (SERVER_PORT, 8000) is free
	@go run . pannier:doctor --port

.PHONY: setup
setup: .env ## Create the tables and load the demo content (prints the admin password once)
	go run . migrate
	go run . pannier:migrate -n
	go run . db:seed

.PHONY: dev
dev: port setup ## Set up, then serve the site on http://localhost:8000 (admin at /admin) with a queue worker and the scheduler
	go build -o fernhallow .
	@trap 'kill 0' INT TERM EXIT; ./fernhallow queue:work & ./fernhallow schedule:work & ./fernhallow

.PHONY: worker
worker: ## Run the queue worker only: emails, the payment's webhook, the holds' processes
	go run . queue:work

.PHONY: scheduler
scheduler: ## Run the scheduler only: pre-arrival emails, the arrivals report, Pannier's tasks
	go run . schedule:work

.PHONY: test
test: ## Run the tests
	go vet ./...
	go test ./...

.PHONY: types
types: ## Write content/types_gen.go again after changing a collection
	go run . pannier:generate --go content/types_gen.go
