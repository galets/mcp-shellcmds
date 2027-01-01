VERSION := $(shell cat VERSION)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build test

build:
	go build -ldflags "$(LDFLAGS)" -o dist/mcp-shellcmds ./cmd/mcp-shellcmds

test:
	go test -race ./...
