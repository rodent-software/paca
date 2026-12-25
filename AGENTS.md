# Agents

This project uses [vole](https://vole.rodent.software) as its forge.

Run `vole guide` for detailed usage information.

Run `vole workflow check` and `vole workflow run verify` before pushing. The
verify workflow checks formatting, `go vet`, `golangci-lint`, builds, license and
vulnerability scans, installers, docs, and the race test suite with a coverage
floor. When Paca is unavailable, run `gofmt -l .`, `go vet ./...`,
`golangci-lint run ./...`, and the race tests with `scripts/check-coverage.py`
locally, as listed in `.vole/workflows/verify.yaml`.
