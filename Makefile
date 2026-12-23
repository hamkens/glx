.DEFAULT_GOAL := build

GO ?= go
BINARY := glx
COMMAND := ./cmd/$(BINARY)

.PHONY: build run install test test-herdr lint fmt

build:
	$(GO) build -o $(BINARY) $(COMMAND)

run: build
	./$(BINARY) $(ARGS)

install:
	$(GO) install $(COMMAND)

test:
	$(GO) test $(TEST_ARGS) ./...

test-herdr:
	node --test contrib/herdr/snapshot.test.mjs
	herdr-app check contrib/herdr/workspace-status-glx

lint:
	$(GO) vet ./...

fmt:
	gofmt -w internal/ cmd/
