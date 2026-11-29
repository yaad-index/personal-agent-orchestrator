# Builds pao with its version, commit and build time stamped in, so
# `pao version` names the release and commit it was built from.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo devel)
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

.PHONY: build test
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/pao ./cmd/pao

test:
	go test ./...
