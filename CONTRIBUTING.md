# Contributing to Torque

## Ground rules

- **Docs first.** A new public API starts as a docs page with examples. Agree on the
  API there before implementing it.
- **No third-party dependencies in core packages.** Drivers that need SDKs (S3, Redis,
  and so on) live in their own Go modules.
- **Performance is a feature.** Anything on the request path needs a benchmark. CI
  fails a pull request that adds allocations to an existing benchmark or slows it by
  more than 15%.
- **Secure defaults.** If a setting can be unsafe, the default is the safe value and
  the unsafe value is documented as such.

## Workflow

```bash
make test race lint bench
```

1. Tests go next to the code (`foo_test.go`). Prefer table tests and `httptest`.
2. Run `gofmt` (or `make fmt`) before committing.
3. Keep pull requests focused; describe the user-visible change and any benchmark impact.

## Supported Go versions

The latest two Go releases. CI tests both on Linux, macOS and Windows.
