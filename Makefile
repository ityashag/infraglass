# Common development tasks. Everything runs offline except `make tools`.
GO       ?= go
BIN      ?= bin/infraglass
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null)
LDFLAGS  := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

.PHONY: build test race lint fmt vuln sec fuzz fixtures aws-fixtures demo site docker check release-snapshot clean

build: ## Build the binary into bin/
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/infraglass

test: ## Run the tests
	$(GO) test -count=1 ./...

race: ## Run the tests with the race detector
	$(GO) test -race -count=1 ./...

lint: ## Lint (golangci-lint v2)
	golangci-lint run ./...

fmt: ## Format the code
	golangci-lint fmt ./...

vuln: ## Check dependencies for known vulnerabilities
	govulncheck ./...

sec: ## Static security analysis
	gosec -quiet ./...

fuzz: ## Fuzz the parsers for 30 seconds each
	$(GO) test -run='^$$' -fuzz='^FuzzLoad$$' -fuzztime=30s ./internal/inventory
	$(GO) test -run='^$$' -fuzz='^FuzzConfigAddress$$' -fuzztime=30s ./internal/inventory
	$(GO) test -run='^$$' -fuzz='^FuzzApply$$' -fuzztime=30s ./internal/live

fixtures: ## Regenerate testdata/fixtures with the installed Terraform (offline)
	./scripts/gen-fixtures.sh

aws-fixtures: ## Regenerate testdata/fixtures/aws with the real AWS provider on LocalStack (Docker)
	./scripts/gen-aws-fixtures.sh

demo: build ## Open the viewer on the built-in sample
	$(BIN) demo

site: ## Build the documentation website into _site
	$(GO) run ./tools/sitegen -out _site -version $(VERSION)

docker: ## Build the container image as infraglass:dev
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t infraglass:dev .

check: lint race vuln sec ## Everything CI checks

release-snapshot: ## Build release archives locally without publishing
	goreleaser release --snapshot --clean

clean:
	rm -rf bin dist _site
