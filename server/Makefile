.PHONY: dev build test migrate-up migrate-down lint

# Development: run with hot reload (requires air)
dev:
	air

# Build the binary
build:
	cd web && npm ci && npm run build
	go build -o freereps ./cmd/freereps

# Unit tests without a database
test:
	go test ./...

# Unit and integration tests; starts TimescaleDB in Docker
test-integration:
	../scripts/test

# Run database migrations up
migrate-up:
	go run ./cmd/freereps -migrate-only

# Run database migrations down
migrate-down:
	@echo "Use golang-migrate CLI: migrate -path migrations -database postgres://... down"

# The check CI runs, frontend build and script tests included.
lint:
	../scripts/lint
