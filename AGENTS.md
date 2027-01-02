# AGENTS.md

This file provides guidance to AI agents when working with code in this repository.

## Commands

```bash
# Build (uses nix)
make build          # or: nix build

# Run tests
go test ./...       # unit tests, including internal/client against the mock
make test           # or: nix run .#tests (integration tests)

# Lint / format
nix flake check     # runs actionlint, nixfmt, gofmt via treefmt, and the gen/schema.json drift check

# Regenerate checked-in pipeline outputs
make generate       # gen/schema.json, gen/go.mod.patch, gen/gomod2nix.toml

# Update go dependencies
make tidy   # runs go mod tidy + gomod2nix

# Update nix flake inputs
make update         # or: nix flake update

# Build individual nix packages
nix build .#tools       # CLI tools binary
nix build .#bin.src     # generated provider Go source
nix build               # final provider binary (default)
```

## Architecture

This project generates a Terraform provider for pfSense entirely from the pfSense REST API's OpenAPI spec, using a Nix-driven pipeline. Only `internal/client`, the request code every resource shares, is written by hand; the rest of the provider is generated.

Single Go module at repo root; CLI tools live in `cmd/`.

### Code generation pipeline (nix build order)

1. **`nix/tools.nix`** — builds CLI tools from `cmd/` (`patch-openapi`, `gen-config`, `gen-main`, `slurp-source`, `patch-provider`); `slurp-source` fetches `config.go` from upstream HashiCorp repo (do not edit `internal/config/config.go` manually).
2. **`nix/openapi.nix`** — fetches pfSense REST API OpenAPI JSON from GitHub releases; runs `patch-openapi` to flatten `allOf` entries, producing a spec compatible with the HashiCorp generator.
3. **`nix/provider-spec.nix`** — runs `gen-config` then calls `a2b`'s `genProviderSpec` (wraps `tfplugingen-openapi`) to produce `schema.json`.
4. **`nix/provider-src.nix`** calls `a2b`'s `genProvider` + `scaffold` (wraps `tfplugingensdk`) with the checked-in `gen/schema.json` to produce the provider's schemas and its scaffold, which `patch-provider` fills in. It also copies in `internal/client` without its tests. `nix/default.nix` compiles the result into the final provider binary.

The pipeline is split at `schema.json` to avoid import-from-derivation: the provider source is generated from the committed schema, and `nix/default.nix` reads the provider's `gomod2nix.toml` at evaluation time, so both are committed under `gen/` rather than read out of a derivation, along with the `go.mod.patch` applied to the generated source.
Everything in `gen/` is written by `make generate`; do not edit it by hand. The `schema` flake check fails when the committed `gen/schema.json` differs from what `nix/provider-spec.nix` produces.

### Go code roles

| Path                        | Purpose                                                                                                                                             |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cmd/patch-openapi/`        | Flattens `allOf` schemas in OpenAPI doc via `libopenapi`                                                                                            |
| `cmd/gen-config/`           | Builds `config.Config` from OpenAPI model and writes YAML; `resources/` derives the resources from the spec and declares each model's Key        |
| `cmd/gen-main/`             | Generates `main.go` for the provider binary                                                                                                         |
| `cmd/slurp-source/`         | Extracts `config.go` from upstream HashiCorp repo using Go's AST                                                                                    |
| `cmd/patch-provider/`       | Patches the scaffolded provider Go source with the derived resources                                                                                |
| `internal/client/`          | The CRUD code every generated resource shares; copied into the generated source, and tested with `go test ./internal/client` against `mock/`        |
| `internal/config/config.go` | **Generated** — copied from `hashicorp/terraform-plugin-codegen-openapi`; defines `Config`, `Resource`, `DataSource`, `OpenApiSpecLocation` structs |
| `mock/`                     | Mock pfSense HTTP server for integration tests                                                                                                      |
| `test/`                     | Integration tests                                                                                                                                   |

### Key dependencies

- `github.com/pb33f/libopenapi` — OpenAPI v3 parsing and bundling
- `github.com/unmango/go` — `world` package (OS abstraction for testability), `cli` utilities
- `gomod2nix` — keeps `nix/gomod2nix.toml` in sync with `go.mod` for reproducible Nix builds
- `a2b` (flake input `UnstoppableMango/a2b`) — provides `genProviderSpec` and `genProvider` Nix functions that wrap the HashiCorp tfplugingen-openapi toolchain

### Adding a new resource

Resources are derived from the pinned spec by `resources.Derive` (ADR 0002); `cmd/gen-config` and `cmd/patch-provider` both call it, so no resource is listed by hand.
A model with no Key and no `descr` or `description` field for a Marker is skipped until it gets an entry in `Declared` in `cmd/gen-config/resources/resources.go`, which also holds create-only fields and the models whose writes stay asynchronous.
After changing either, or the pin in `nix/openapi.nix`, run `make generate` and commit `gen/`, which the provider build reads.

## Agent skills

### Issue tracker

Issues are tracked in this repo's GitHub Issues, through the `gh` CLI.
See `docs/agents/issue-tracker.md`.

### Triage labels

The five default triage labels, each named after its role: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`.
See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `CONTEXT.md` and `docs/adr/` at the repo root.
See `docs/agents/domain.md`.
