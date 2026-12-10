# Restore Hub Go SDK

[![CI](https://github.com/restorehub-dev/restorehub-go/actions/workflows/ci.yml/badge.svg)](https://github.com/restorehub-dev/restorehub-go/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/restorehub-dev/restorehub-go.svg)](https://pkg.go.dev/github.com/restorehub-dev/restorehub-go)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Official Go client for the [Restore Hub](https://restorehub.net) API: Discord
verification, server backups and member restore. All 182 operations of the public
OpenAPI spec, `context.Context` everywhere, typed errors, `Retry-After`-aware retries,
range-over-func pagination and webhook verification. No dependencies outside the
standard library.

## Install

```bash
go get github.com/restorehub-dev/restorehub-go
```

Requires Go 1.23+.

## Quickstart

```go
ctx := context.Background()
c := restorehub.NewClient(os.Getenv("RESTOREHUB_API_KEY"))

for server, err := range c.Servers.IterServers(ctx, nil) { // follows every page
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(string(server))
}

pulls, err := c.Members.ListPulls(ctx, "SERVER_ID", &restorehub.ListPullsParams{Limit: 50})
```

Services follow the spec's tags (`c.Servers`, `c.Members`, `c.Backups`, `c.Templates`,
`c.Widget`, `c.ServerConfig`, `c.Bots`, `c.Blacklist`, `c.Billing`, `c.Marketplace`,
`c.Ads`, `c.APIKeys`, `c.AuditLog`, ...). Path parameters are positional strings, query
parameters go in a `*XxxParams` struct (zero values are omitted), and request bodies are
any JSON-marshalable value. Endpoints with a response schema in the spec return typed
structs; the rest return `json.RawMessage`.

## Errors

Every non-2xx response is an `*restorehub.APIError` carrying the full envelope,
including plan errors:

```go
_, err := c.Members.CreatePull(ctx, serverID, body)
var apiErr *restorehub.APIError
switch {
case errors.Is(err, restorehub.ErrPlan) && errors.As(err, &apiErr):
    fmt.Println(apiErr.Code, apiErr.Plan, apiErr.RequiredPlan, apiErr.UpgradeURL, apiErr.Limit)
case errors.Is(err, restorehub.ErrRateLimited) && errors.As(err, &apiErr):
    fmt.Println("retry in", apiErr.RetryAfter)
case errors.Is(err, restorehub.ErrNotFound):
}
```

Sentinels: `ErrBadRequest`, `ErrUnauthorized`, `ErrForbidden`, `ErrPlan`, `ErrNotFound`,
`ErrConflict`, `ErrRateLimited`, `ErrServer`. Transport failures are `*ConnectionError`.

## Retries

`WithMaxRetries(n)` (default 2). 429 is retried on every method after `Retry-After`;
5xx and network errors are retried for GET only, because most writes are not idempotent.

## Webhooks

```go
http.Handle("/webhooks/restorehub", restorehub.WebhookMiddleware(secret, handler))
// or by hand:
err := restorehub.VerifyWebhook(rawBody, r.Header.Get(restorehub.SignatureHeader), secret, restorehub.DefaultWebhookTolerance)
```

See `examples/webhook`.

## Development

```bash
go generate ./...   # runs scripts/generate.py (Python 3 stdlib) against spec/openapi.json
go test ./...
golangci-lint run
```

`zz_generated_*.go` are generated; change the generator instead.

## License

MIT
