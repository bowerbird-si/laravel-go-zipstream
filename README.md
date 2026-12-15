# laravel-go-zipstream

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-zipstream/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-zipstream/actions/workflows/ci.yml) [![status: pre-release](https://img.shields.io/badge/status-pre--release-orange?style=flat)](#status-and-licence) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://github.com/bowerbird-si/laravel-go-zipstream/blob/main/docs/index.md) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%2050%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE)
<!-- /kit:badges -->

Go port of [`stechstudio/laravel-zipstream`](https://github.com/stechstudio/laravel-zipstream): streaming ZIP and ZIP64 downloads with Content-Length prediction.

It aims to produce the same output as the PHP package on Laravel for Go, and is tested against fixtures
that PHP itself generates.

**Status:** in development, not released yet.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-zipstream
```

```go
package zipstream_test

import (
	"archive/zip"
	"bytes"
	"fmt"

	"github.com/bowerbird-si/laravel-go-zipstream"
)

func Example() {
	var output bytes.Buffer
	stream, err := zipstream.New(&output)
	if err != nil {
		panic(err)
	}
	if err := stream.AddFile("hello.txt", []byte("Hello, ZIP!")); err != nil {
		panic(err)
	}
	if _, err := stream.Finish(); err != nil {
		panic(err)
	}

	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		panic(err)
	}
	fmt.Println(archive.File[0].Name)
	// Output: hello.txt
}
```

The same code is in [`example_test.go`](example_test.go); CI compiles it, and runs it when it has an `// Output:` line.

## PHP parity

<!-- kit:parity -->
Follows [stechstudio/laravel-zipstream](https://github.com/stechstudio/laravel-zipstream) 5.15.0 (commit `d8830a5d9b06`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 40 | 36 | 4 | 0 | 50 | 2026-12-15 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-zipstream/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

- Store output follows the ZIP records emitted by ZipStream-PHP. Deflate uses Go's standard-library
  encoder, so compressed bytes and sizes can differ from PHP's zlib output.
- Strict simulation can forecast stored byte slices and local regular files from their known sizes.
  Simulation replay checks the predicted output size.
- Entry paths reject traversal segments, drive prefixes, and control bytes. ASCII conversion uses a
  built-in subset of Laravel's transliteration mappings.
- Remote sources require explicit opt-in and enforce host, address, redirect, and response size limits.
- Use Laravel storage disks for S3 objects. The default source factory rejects standalone `s3://` URLs.
- The adapter streams inside the Laravel process. PHP's external handoff server, callback route, and
  Artisan commands are outside the Go adapter's API.

## Installation and configuration

See the [guide](https://github.com/bowerbird-si/laravel-go-zipstream/blob/main/docs/index.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-zipstream` | `go.laravel.com` v0.3.0 | v0.3.0 | v0.3.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
48 tests · 50 PHP fixtures · 5 fuzz targets (counted by `kit readme`)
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

Based on [stechstudio/laravel-zipstream](https://github.com/stechstudio/laravel-zipstream). Its licence notice is in [NOTICE](NOTICE).

## Status and licence

Maintenance status: active.

<!-- kit:licence -->
Licence: [MIT](LICENSE).
<!-- /kit:licence -->

Community package, not affiliated with Laravel.
