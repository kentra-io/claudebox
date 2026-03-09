.PHONY: build test test-e2e test-e2e-short clean install

# Build the cb binary
build:
	go build -o cb .

# Run unit tests
test:
	mkdir -p $(HOME)/tmp && GOTMPDIR=$(HOME)/tmp go test ./...

# Run E2E tests (requires Docker + Claude auth)
test-e2e:
	cd test/e2e && go test -v -count=1

# Run E2E tests without Claude API calls
test-e2e-short:
	cd test/e2e && go test -v -short -count=1

# Build Docker images via the CLI
images: build
	./cb build

# Install to GOPATH/bin
install:
	go install .

# Clean build artifacts
clean:
	rm -f cb
	rm -f /tmp/cb-e2e-test
