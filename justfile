# store dev tasks — run `just` (or `just --list`) to see recipes.
#
# Common flows:
#   just dev        # build+install the dev plugin, test, regen examples with it
#   just ci         # what CI verifies: lint, build, test (mutates nothing)
#   just regen      # rewrite every committed artifact: stubs, goldens, examples
#
# Requires: go, buf, protoc-gen-go (for `stubs`). Install buf via
# `brew install bufbuild/buf/buf`.
#
# Note: a Homebrew-installed protoc-gen-store can sit earlier on PATH and
# shadow `just install`'s build. The recipes that run the plugin (examples) use
# ./bin via a PATH override so the build under test always wins; `just which`
# shows the resolution order.

# The dev plugin is built into ./bin and that dir is prepended to PATH for buf,
# so a brew/global protoc-gen-store never shadows the build under test.
bin := justfile_directory() / "bin"

# -buildvcs=false stamps the generated-file version banner as "dev" (matching the
# committed goldens/examples) instead of the git tag + "+dirty" working-tree
# version, so regeneration doesn't churn every banner line.
_flags := "-buildvcs=false"

# List recipes (default when you run bare `just`).
_default:
    @just --list

# Build the dev plugin into ./bin (version banner: "dev").
build:
    mkdir -p {{bin}}
    go build {{_flags}} -o {{bin}}/protoc-gen-store ./plugin/cmd/protoc-gen-store

# Install the dev plugin onto your Go bin (GOBIN) for use in other projects.
install:
    go install {{_flags}} ./plugin/cmd/protoc-gen-store

# Show every protoc-gen-store on PATH, in resolution order, with versions.
which:
    @for p in $(which -a protoc-gen-store 2>/dev/null); do printf '%s\t' "$p"; "$p" --version; done || echo "none on PATH (run: just install)"

# Regenerate the forwarding stubs for both vocabularies (store#87):
#   plugin/pb/storepbv1/aliases.go          store.v1, this module
#   plugin/entity/pb/entitypbv1/aliases.go  entity.v1, the neutral vocabulary
# They forward to the Buf SDK pinned in go.mod. After changing a proto: buf push,
# go get buf.build/gen/go/the-protobuf-project/store/{protocolbuffers,grpc}/go@<commit>,
# then run this.
stubs:
    go generate ./plugin/pb/... ./plugin/entity/pb/...

# Format Go sources in place.
fmt:
    gofmt -w plugin migrate

# Static checks: gofmt diff, go vet, buf lint (mutates nothing).
lint:
    @test -z "$(gofmt -l plugin migrate)" || { echo "unformatted files (run: just fmt):"; gofmt -l plugin migrate; exit 1; }
    go vet ./...
    buf lint

# Run unit + golden tests.
test:
    go test ./...

# Rewrite golden fixtures after an intentional output change, then re-test.
update-goldens:
    go test ./plugin/factory/wire -run TestGolden -update
    go test ./...

# Regenerate every example under examples/generated/, laid out as
# <language>/<feature>/<example>, with the freshly-built ./bin plugin (not a
# global one).
examples: build
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.example.yaml
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.sensors.yaml
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.search.yaml
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.references.yaml
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.library.yaml
    @echo "examples regenerated with $(./bin/protoc-gen-store --version)"

# Regenerate the sensors example (the Rust InfluxDB 3 / Arrow client) with the
# freshly-built ./bin plugin.
sensors: build
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.sensors.yaml

# Regenerate the library example (Rust repositories, lang=rust
# target=repository, and the DDL they are checked against) and its descriptor
# set with the freshly-built ./bin plugin.
library: build
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.library.yaml
    buf build --path examples/proto/library/v1/library.proto --exclude-source-info -o examples/library-rust/library.binpb

# Regenerate the references example (reference integrity) with the
# freshly-built ./bin plugin.
references: build
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.references.yaml

# Regenerate the search example (projections searched on Postgres and
# OpenSearch) with the freshly-built ./bin plugin.
search: build
    PATH="{{bin}}:$PATH" buf generate --template buf.gen.search.yaml

# Run the search example's tests against a throwaway Postgres and OpenSearch,
# e.g. STORE_TEST_POSTGRES_DSN="..." STORE_TEST_OPENSEARCH_URL=http://localhost:19201 just test-search
test-search:
    cd examples && go test -count=1 ./search/

# Run the references example's tests against a throwaway Postgres, e.g.
#   STORE_TEST_POSTGRES_DSN="host=localhost port=55432 user=postgres dbname=postgres sslmode=disable" just test-references
test-references:
    cd examples && go test -count=1 ./references/

# Build the examples module to confirm the generated GORM structs compile.
build-examples:
    cd examples && go build ./...

# Run the sensors example: the generated Rust client against Arrow captures,
# and against InfluxDB 3 too when INFLUX_HOST / INFLUX_TOKEN / INFLUX_DATABASE
# are set.
test-sensors:
    cd examples/sensors && cargo test

# Run the library example: the generated Rust repositories' descriptors
# against the sql target's DDL, and round trips on SQLite, over the runtime-rs
# commit examples/library-rust/Cargo.toml pins.
test-library:
    cd examples/library-rust && cargo test

# Run every example against the generated code: the Go examples (the search
# and references tests skip without STORE_TEST_POSTGRES_DSN and
# STORE_TEST_OPENSEARCH_URL) and the Rust sensors and library examples.
test-examples: build-examples test-sensors test-library
    cd examples && go test -count=1 ./...

# Regenerate every committed artifact: stubs, goldens, examples.
regen: stubs update-goldens examples

# Mirror CI's stub gate: forwarding files current, and the pinned SDK built
# from the protos in protobuf/.
verify-stubs: stubs
    @git diff --exit-code -- plugin/pb/ plugin/entity/pb/ || { echo "stubs are stale — commit the regenerated stubs"; exit 1; }
    buf build protobuf --exclude-source-info -o /tmp/store-image.binpb
    STUBS_IMAGE=/tmp/store-image.binpb go test -count=1 ./plugin/pb/storepbv1/

# Verify everything CI checks: lint, stubs current, build, race tests.
ci: lint verify-stubs build
    go test -race ./...

# Regen stubs, install+build the dev plugin, test, regen+compile examples with it.
dev: stubs install build test examples build-examples
    @echo "dev plugin installed, stubs + examples regenerated with the dev build, tests passed"

# Remove build artifacts.
clean:
    rm -rf {{bin}}
