BINARY   := commitment-issues
FRONTEND := frontend
BACKEND  := backend
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS  := -ldflags "-X main.version=$(VERSION) -s -w"

.PHONY: all build dist install test lint clean frontend backend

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
	cd $(BACKEND) && go build $(LDFLAGS) -tags embedfrontend -o ../$(BINARY) ./main.go
	@echo "✓ Binary: ./$(BINARY)"

## Build the backend without the embedded frontend (dev mode: serves ../frontend/dist).
backend-dev:
	@echo "→ Building backend (dev mode)..."
	cd $(BACKEND) && go build $(LDFLAGS) -o ../$(BINARY) ./main.go
	@echo "✓ Binary: ./$(BINARY)"

## Cross-compile for all platforms
dist: frontend
	mkdir -p dist
	cd $(BACKEND) && GOOS=darwin  GOARCH=arm64  go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-darwin-arm64   ./main.go
	cd $(BACKEND) && GOOS=darwin  GOARCH=amd64  go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-darwin-amd64   ./main.go
	cd $(BACKEND) && GOOS=linux   GOARCH=amd64  go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-linux-amd64    ./main.go
	cd $(BACKEND) && GOOS=windows GOARCH=amd64  go build $(LDFLAGS) -tags embedfrontend -o ../dist/$(BINARY)-windows-amd64.exe ./main.go
	@echo "✓ Binaries in ./dist/"

## Run all Go tests
test:
	cd $(BACKEND) && go test ./... -count=1

## Install to PATH
install: build
	@if exist "C:\Windows" ( \
		copy /Y $(BINARY).exe "%USERPROFILE%\.local\bin\ci.exe" \
	) else ( \
		cp ./$(BINARY) /usr/local/bin/ci \
	)

## Clean build artifacts
clean:
	-del /Q $(BINARY).exe $(BINARY) 2>nul || rm -f $(BINARY) $(BINARY).exe
	-rmdir /S /Q dist 2>nul || rm -rf dist
	-rmdir /S /Q $(FRONTEND)\dist 2>nul || rm -rf $(FRONTEND)/dist
