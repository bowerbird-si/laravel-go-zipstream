# laravel-go-zipstream

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-zipstream/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-zipstream/actions/workflows/ci.yml) [![status: pre-release](https://img.shields.io/badge/status-pre--release-orange?style=flat)](#status-and-licence) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://github.com/bowerbird-si/laravel-go-zipstream/blob/main/docs/index.md) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%2050%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE)
<!-- /kit:badges -->

Go port of [`stechstudio/laravel-zipstream`](https://github.com/stechstudio/laravel-zipstream) and [`maennchen/zipstream-php`](https://github.com/maennchen/ZipStream-PHP): streaming ZIP and ZIP64 downloads with `Content-Length` prediction.

It streams ZIP archives directly to HTTP responses, files, or `go.laravel.com/storage` disks in constant memory, tested against fixtures that PHP itself generates.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-zipstream
```

```go
package main

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-zipstream/laravelzipstream"
)

func appOptions() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{laravelzipstream.New()},
		Routes: laravel.Routes{
			API: func(routes *routing.Router, _ *config.Config) {
				routes.Get("/reports", func(r *web.Request) *web.Response {
					return laravelzipstream.Create(r.Context(), "reports").
						AddRaw([]byte("quarter,revenue\n"), "report.csv").
						Response()
				})
			},
		},
	}
}
```

The same route is tested in [`laravelzipstream/example_test.go`](laravelzipstream/example_test.go); pass `laravel.Options` to `laravel.New` in `main`. A standalone, standard-library-only core example that runs in CI is in [`example_test.go`](example_test.go).

## PHP parity

<!-- kit:parity -->
Follows [stechstudio/laravel-zipstream](https://github.com/stechstudio/laravel-zipstream) 5.15.0 (commit `d8830a5d9b06`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 40 | 35 | 5 | 0 | 50 | 2026-12-15 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-zipstream/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

- **`core.entry_name_sanitization`:** Strips leading slashes and replaces Windows-illegal characters, and rejects traversal segments (`.` / `..`), Windows drive prefixes, trailing dots or spaces, Windows reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `COM1`-`9`, `LPT1`-`9`), NUL bytes, and ASCII control characters.
- **`core.http_headers`:** Defaults to `Cache-Control: private, no-store` and omits `Pragma: public` so shared caches do not store authenticated downloads. `Content-Type`, RFC 5987 `Content-Disposition`, and `Content-Transfer-Encoding` match PHP.
- **`builder.add_remote_http`:** Remote HTTP/HTTPS fetching is disabled by default (`ZIPSTREAM_ALLOW_REMOTE_FILES=false`). Opted-in requests enforce scheme checks, optional `AllowedHosts`, pinned DNS resolution with private/metadata IP blocking, redirect limits, timeouts, and response byte limits.
- **`source.standalone_s3_uri`:** Standalone `s3://` URIs are rejected by the default factory; use `AddFromDisk`, `SaveToDisk`, and `CacheToDisk` with a configured `go.laravel.com/storage` S3 disk.
- **`handoff.external_server_and_commands`:** Streams archives in-process in goroutines with bounded memory; PHP's external handoff server, callback route, and Artisan commands are omitted.
- **Deflate byte streams:** Uncompressed (`Store`) archives match ZipStream-PHP 3.2.2 records and exact byte lengths. Compressed (`Deflate`) entries use Go's `compress/flate` encoder, so compressed bytes can differ from PHP's zlib while extracting to identical bytes and CRC-32 values.

## Installation and configuration

See the [guide](https://github.com/bowerbird-si/laravel-go-zipstream/blob/main/docs/index.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-zipstream` | `go.laravel.com` v0.3.0 | v0.3.0 | v0.3.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
51 tests · 50 PHP fixtures · 5 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

<!-- kit:related -->
## Related packages

- [`laravel-rust-zipstream`](https://github.com/bowerbird-si/laravel-rust-zipstream): the Rust version of this package.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [stechstudio/laravel-zipstream](https://github.com/stechstudio/laravel-zipstream) and
[maennchen/zipstream-php](https://github.com/maennchen/ZipStream-PHP). Their licence notices are in [NOTICE](NOTICE).

## Status and licence

Maintenance status: active.

<!-- kit:licence -->
Licence: [MIT](LICENSE).
<!-- /kit:licence -->

Community package, not affiliated with Laravel.
