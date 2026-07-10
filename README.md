# herdr-sheepdog

Herdr Sheepdog is a Go 1.26 Herdr plugin that safely resumes recognized agent rate limits and transient failures.

## Make targets

- `make build` — build all packages with `CGO_ENABLED=0`.
- `make test` — run `go test ./...` with `CGO_ENABLED=0`.
- `make fmt-check` — fail if `gofmt -l .` reports any files.
- `make vet` — run `go vet ./...` with `CGO_ENABLED=0`.
- `make staticcheck` — install `staticcheck` into `.tmp/bin` if needed, then run it with `CGO_ENABLED=0`.
- `make lint` — install `golangci-lint` into `.tmp/bin` if needed, then run the curated repo config with `CGO_ENABLED=0`.
- `make generate-check` — run `go generate ./...` and fail if it creates drift against tracked files.
- `make verify` — foundation verification baseline: fmt check, vet, staticcheck, curated golangci-lint, generated-code drift check, no-CGO build, and no-CGO tests.

## Lint curation

The repo keeps `golangci-lint` intentionally small and high-signal during the foundation DAG. The curated set is:

- `errcheck`
- `govet`
- `ineffassign`
- `staticcheck`
- `unused`

This overlaps with the standalone `staticcheck` step on purpose: CI runs both the direct tool required by the spec and the curated `golangci-lint` surface that later DAGs can extend deliberately.
