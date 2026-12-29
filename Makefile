.DEFAULT_GOAL := check
.PHONY: check fmt fmt-check lint vet test build run
check: fmt-check lint vet test build
fmt:
	gofmt -w .
fmt-check:
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
lint:
	go tool -modfile=tools/go.mod golangci-lint run
vet:
	go vet ./...
test:
	go test -race ./...
build:
	go build -trimpath -o bin/bookworm-api ./cmd/bookworm-api
run:
	@test -f .env.development || { echo "Create .env.development from .env.example first." >&2; exit 1; }
	@set -eu; set -a; . ./.env.development; set +a; exec go run ./cmd/bookworm-api
