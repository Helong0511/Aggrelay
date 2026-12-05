GO ?= go

.PHONY: fmt vet test race build run migrate

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

build:
	$(GO) build ./...

run:
	$(GO) run ./cmd/aggrelay-api -config configs/aggrelay-api.yaml

migrate:
	$(GO) run ./cmd/aggrelay-migrate -config configs/aggrelay-api.yaml
