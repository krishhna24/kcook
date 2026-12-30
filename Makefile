.PHONY: build test race vet lint fmt fmt-check check demo demo-video doctor bench-dry gated measure release-snapshot

SQLITE_SRC  ?= $(CURDIR)/workspace/sqlite

GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := $(if $(wildcard $(CURDIR)/.kcook/tools/golangci-lint),$(CURDIR)/.kcook/tools/golangci-lint,go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION))

GORELEASER_CROSS := ghcr.io/goreleaser/goreleaser-cross:v1.27.3-8

build: ; go build -o kcook ./cmd/kcook
test:  ; go test ./...
race:  ; go test -race ./...
vet:   ; go vet ./...
lint:  ; $(GOLANGCI_LINT) run ./...
fmt:   ; $(GOLANGCI_LINT) fmt ./...
fmt-check: ; $(GOLANGCI_LINT) fmt --diff ./...
check: vet lint race

demo: build ; ./scripts/demo.sh
demo-video: ; sh assets/demo/render.sh
doctor: build ; ./kcook doctor
bench-dry: build
	./kcook bench --agent noop,direct --attempts 1 --tasks masked-abs,masked-hex,masked-upper \
		--validate dry --out .kcook/bench-dry

gated:
	KCOOK_SQLITE_SRC=$(SQLITE_SRC) KCOOK_SQLITE_BIN=$(CURDIR)/.kcook/bench-oracle/sqlite3 \
		KCOOK_SQLITE_HISTORY=$(CURDIR)/workspace/sqlite-history go test -count=1 ./...

measure:
	go run ./cmd/kcook measure oracle && go run ./cmd/kcook measure recall && go run ./cmd/kcook measure clang

release-snapshot:
	docker run --rm -e GOTOOLCHAIN=auto \
		-e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0=/src \
		-v $(CURDIR):/src -w /src $(GORELEASER_CROSS) release --snapshot --clean --skip=sign,sbom
