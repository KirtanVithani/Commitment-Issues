BINARY   := commitment-issues
FRONTEND := frontend
BACKEND  := backend
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS  := -ldflags "-X main.version=$(VERSION) -s -w"
GOOS_LOCAL := $(shell cd $(BACKEND) && go env GOOS)

ifeq ($(GOOS_LOCAL),windows)
BIN_FILE := $(BINARY).exe
INSTALL_NAME := ci.exe
else
BIN_FILE := $(BINARY)
INSTALL_NAME := ci
endif

.PHONY: all build dist install test lint clean frontend backend backend-dev copy-embed

all: build

## Build frontend then backend binary
build: frontend backend

## Copy the built SPA into the embed source tree (run after frontend build).
copy-embed:
	@echo "→ Copying frontend dist into embed tree..."
	node scripts/copy-embed.mjs
	@echo "✓ Embed tree ready"

frontend:
	@echo "→ Building frontend..."
	cd $(FRONTEND) && npm install --silent && npm run build
	$(MAKE) copy-embed
	@echo "✓ Frontend built"

backend:
	@echo "→ Building backend (embedded frontend)..."
	cd $(BACKEND) && go build $(LDFLAGS) -tags embedfrontend -o ../$(BIN_FILE) ./main.go
	@echo "✓ Binary: ./$(BIN_FILE)"

## Build the backend without the embedded frontend (dev mode: serves ../frontend/dist).
backend-dev:
	@echo "→ Building backend (dev mode)..."
	cd $(BACKEND) && go build $(LDFLAGS) -o ../$(BIN_FILE) ./main.go
	@echo "✓ Binary: ./$(BIN_FILE)"

## Cross-compile for all supported platforms plus SHA-256 checksums.
dist: frontend
	mkdir -p dist
	cd $(BACKEND) && GOOS=darwin  GOARCH=arm64 go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-darwin-arm64 ./main.go
	cd $(BACKEND) && GOOS=darwin  GOARCH=amd64 go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-darwin-amd64 ./main.go
	cd $(BACKEND) && GOOS=linux   GOARCH=amd64 go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-linux-amd64 ./main.go
	cd $(BACKEND) && GOOS=linux   GOARCH=arm64 go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-linux-arm64 ./main.go
	cd $(BACKEND) && GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-windows-amd64.exe ./main.go
	cd $(BACKEND) && GOOS=windows GOARCH=arm64 go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-windows-arm64.exe ./main.go
	@cd dist && ( command -v sha256sum >/dev/null 2>&1 && sha256sum * > SHA256SUMS || shasum -a 256 * > SHA256SUMS )
	@echo "✓ Binaries and SHA256SUMS in ./dist/"

## Run all Go tests
test:
	cd $(BACKEND) && go test ./... -count=1

## Install to $(HOME)/.local/bin/$(INSTALL_NAME)
install: build
	@mkdir -p "$(HOME)/.local/bin"
	cp ./$(BIN_FILE) "$(HOME)/.local/bin/$(INSTALL_NAME)"
	chmod 0755 "$(HOME)/.local/bin/$(INSTALL_NAME)"
	@echo "✓ Installed to $(HOME)/.local/bin/$(INSTALL_NAME)"
	@echo "  Ensure $(HOME)/.local/bin is on your PATH."

## Clean build artifacts
clean:
	rm -f $(BINARY) $(BINARY).exe
	rm -rf dist
	rm -rf $(FRONTEND)/dist
	@echo "✓ Cleaned build artifacts"
