BINARY := vibecockpit
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build run clean docker dist frontend lint lint-go lint-frontend test test-go test-frontend check

frontend:
	cd frontend && npm ci && npm run build

build: frontend
	go build -ldflags="-s -w -X main.version=$(VERSION)" -o $(BINARY) .

run: build
	./$(BINARY)

dev:
	@echo "Start Go API:  ./vibecockpit --web --port 3456"
	@echo "Start Svelte:  cd frontend && npm run dev"

# ─── Quality ───────────────────────────────────────────

lint: lint-go lint-frontend

lint-go:
	golangci-lint run ./...

lint-frontend:
	cd frontend && npx eslint .

test: test-go test-frontend

test-go:
	go test -race ./...

test-frontend:
	cd frontend && npm test

check: lint test
	@echo "All checks passed."

# ─── Build / Release ──────────────────────────────────

clean:
	rm -rf $(BINARY) dist/ frontend/node_modules internal/web/static

docker:
	docker build --build-arg VERSION=$(VERSION) -t $(BINARY)-builder .
	mkdir -p dist
	@id=$$(docker create $(BINARY)-builder) && \
	docker cp $$id:/vibecockpit-linux-amd64 dist/ && \
	docker cp $$id:/vibecockpit-linux-arm64 dist/ && \
	docker cp $$id:/vibecockpit-darwin-amd64 dist/ && \
	docker cp $$id:/vibecockpit-darwin-arm64 dist/ && \
	docker rm $$id
	@echo "Binaries in dist/"

dist: docker
