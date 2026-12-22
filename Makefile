.PHONY: help build test clean release

# Default target
help:
	@echo "Available targets:"
	@echo "  build     - Build the provider binary"
	@echo "  test      - Run tests"
	@echo "  clean     - Clean build artifacts"
	@echo "  release   - Build the Linux x86_64 archive with VERSION=x.y.z"

# Build the provider
build:
	go build -o terraform-provider-regru

# Run tests
test:
	go test -race ./...

# Clean build artifacts
clean:
	rm -f terraform-provider-regru
	rm -rf dist/

# Build the Linux x86_64 archive with VERSION=x.y.z
release:
	./package-linux.sh "$(VERSION)"

# Format code
fmt:
	go fmt ./...

# Lint code
lint:
	golangci-lint run

# Update dependencies
deps:
	go mod tidy
	go mod download
