VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test lint fmt fmt-check vet tidy-check docs docs-check check live-check hooks clean help

## build: compile ./bin/playship
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/playship ./cmd/playship

## install: install playship into GOBIN
install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/playship

## test: run all tests with the race detector
test:
	go test -race -count=1 ./...

## vet: run go vet
vet:
	go vet ./...

## lint: run golangci-lint if installed, otherwise go vet
lint:
	@if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run; else echo "golangci-lint not installed; running go vet"; go vet ./...; fi

## fmt: format all Go files
fmt:
	gofmt -w .

## fmt-check: fail if any Go file is not formatted
fmt-check:
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "Run 'make fmt' on:"; echo "$$unformatted"; exit 1; fi

## tidy-check: fail if go.mod or go.sum is not tidy
tidy-check:
	@go mod tidy -diff || (echo "go.mod or go.sum is not tidy; run 'go mod tidy' and commit the result"; exit 1)

## docs: regenerate docs/COMMANDS.md, docs/ERRORS.md, docs/surface.txt and the table in docs/STABILITY.md
docs:
	go run ./internal/tools/gendocs docs/COMMANDS.md docs/ERRORS.md docs/surface.txt docs/STABILITY.md

## docs-check: fail if the generated docs are out of date
docs-check: docs
	@git add --intent-to-add docs/ERRORS.md docs/surface.txt 2>/dev/null; git diff --exit-code -- docs/COMMANDS.md docs/ERRORS.md docs/surface.txt docs/STABILITY.md || (echo "docs/COMMANDS.md, docs/ERRORS.md, docs/surface.txt or docs/STABILITY.md is out of date; run 'make docs' and commit the result"; exit 1)

## check: everything CI runs
check: fmt-check vet tidy-check test docs-check

## live-check: read a real app on Google Play with the built binary (read-only; uses your profile)
live-check: build
	scripts/live-check.sh ./bin/playship

## hooks: enable the git hooks in .githooks for this clone
hooks:
	git config core.hooksPath .githooks

## clean: remove build output
clean:
	rm -rf bin dist

## help: list targets
help:
	@grep -E '^## ' Makefile | sed 's/^## //'
