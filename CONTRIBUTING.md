# Contributing

1. Endpoint methods and types are generated. To pick up API changes, replace
   `spec/openapi.json` with `https://api.restorehub.net/api/v1/openapi.json` and run
   `go generate ./...` (needs Python 3, stdlib only). Never hand-edit `zz_generated_*.go`.
2. Run `go test -race ./...` and `golangci-lint run` before opening a pull request.
3. Add an entry to `CHANGELOG.md`.

Report security issues privately, see `SECURITY.md`.
