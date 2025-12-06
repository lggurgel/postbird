.PHONY: build run test clean docker docker-up docker-down help

# Build variables
BINARY_NAME=postbird
BUILD_DIR=./bin
GO_FILES=$(shell find . -name '*.go' -type f)

# Default target
all: build

## build: Build the binary
build:
	@echo "Building..."
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=1 go build -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/server

## run: Run the application
run: build
	@echo "Running..."
	$(BUILD_DIR)/$(BINARY_NAME)

## dev: Run with hot reload (requires air)
dev:
	@air -c .air.toml || go run ./cmd/server

## test: Run tests
test:
	@echo "Testing..."
	go test -v -race -coverprofile=coverage.out ./...

## test-coverage: Show test coverage
test-coverage: test
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

## lint: Run linter
lint:
	@golangci-lint run ./... || echo "Install golangci-lint: https://golangci-lint.run/usage/install/"

## fmt: Format code
fmt:
	@gofmt -s -w .
	@goimports -w .

## clean: Clean build artifacts
clean:
	@echo "Cleaning..."
	@rm -rf $(BUILD_DIR)
	@rm -f coverage.out coverage.html
	@rm -f *.db *.db-*

## docker: Build Docker image
docker:
	@echo "Building Docker image..."
	docker build -t postbird:latest .

## docker-up: Start with Docker Compose
docker-up:
	docker compose up -d

## docker-up-monitoring: Start with monitoring stack
docker-up-monitoring:
	docker compose --profile monitoring up -d

## docker-down: Stop Docker Compose
docker-down:
	docker compose down

## docker-logs: View logs
docker-logs:
	docker compose logs -f postbird

## deps: Download dependencies
deps:
	@echo "Downloading dependencies..."
	go mod download
	go mod tidy

## api-test: Run API tests with curl
api-test:
	@echo "=== Health Check ==="
	@curl -s http://localhost:8080/health | jq .
	@echo "\n=== Create Webhook ==="
	@curl -s -X POST http://localhost:8080/api/v1/webhooks \
		-H "Content-Type: application/json" \
		-d '{"url": "https://httpbin.org/post", "description": "Test webhook", "events": ["user.created"]}' | jq .
	@echo "\n=== List Webhooks ==="
	@curl -s http://localhost:8080/api/v1/webhooks | jq .

## help: Show this help
help:
	@echo "Postbird - Webhook Dispatcher Service"
	@echo ""
	@echo "Usage: make [target]"
	@echo ""
	@echo "Targets:"
	@sed -n 's/^##//p' $(MAKEFILE_LIST) | column -t -s ':' | sed -e 's/^/ /'

