.PHONY: build demo miniere test bench release check-go

GO_VERSION := $(shell awk '/^go / {print "go" $$2}' go.mod)
OUT ?= dist

build: check-go
	go build -o macchinazero .

test: check-go
	go vet ./...
	go test -race -count=1 ./...

bench: check-go
	go test -run '^$$' -bench '^Benchmark(Discussion|CommentRanking|GuestHit)$$' -benchmem

demo: check-go
	@sh scripts/demo.sh

miniere: check-go
	@sh scripts/demo.sh miniere

check-go:
	@test "$$(GOTOOLCHAIN=local go env GOVERSION)" = "$(GO_VERSION)" || \
		{ echo "Use $(GO_VERSION) on PATH for a reproducible build." >&2; exit 1; }

# All code, scripts, templates and assets are committed together.
release: check-go
	@test -z "$$(git status --porcelain --untracked-files=normal)" || \
		{ echo "Commit the source tree before building a release." >&2; exit 1; }
	@mkdir -p "$(OUT)"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 GOTOOLCHAIN=local GOFLAGS= GOWORK=off go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$(OUT)/macchinazero" .
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 GOTOOLCHAIN=local GOFLAGS= GOWORK=off go test -mod=readonly -c -trimpath -buildvcs=false -ldflags="-s -w" -o "$(OUT)/check" .
	@git rev-parse HEAD
	@shasum -a 256 "$(OUT)/macchinazero"
