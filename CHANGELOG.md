# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.4.0] - 2026-12-30

### Changed

- **Breaking:** Download names must be a single UTF-8 filename without controls, at most 1024 bytes before and after percent encoding. Fingerprint metadata allows 16,384 elements and 1 MiB of serialized data. File and disk errors report the operation and category.

### Migration from 0.3

Pass `WithOutputName("report.zip")` where you used to pass `WithOutputName("exports/report.zip")`. Keep directory names in the save destination. Use `errors.Is(err, os.ErrNotExist)` or `errors.As` instead of comparing error text. Pass a short identifier in metadata for larger records.

## [0.3.0] - 2026-12-28

Requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Migration from 0.2

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-zipstream v0.2.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/laravel-go-zipstream@v0.3.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-zipstream v0.3.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed.

## [0.2.0] - 2026-12-17

Requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Migration from 0.1

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-zipstream v0.1.0
    go.laravel.com v0.3.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.4.0 github.com/bowerbird-si/laravel-go-zipstream@v0.2.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-zipstream v0.2.0
    go.laravel.com v0.4.0
)
```

No package API changes are needed.

## [0.1.0] - 2026-12-15

### Added

- Standard-library-only streaming ZIP and ZIP64 engine (`zipstream`) ported from `maennchen/zipstream-php` 3.2.2, supporting `Store` and `Deflate`, zero-header data descriptors and two-pass writing, strict and lax archive size simulation, conflict queues (`skip`, `replace`, `rename`, case-insensitive or case-sensitive), ASCII filename transliteration, and RFC 5987 download headers.
- Laravel for Go adapter (`laravelzipstream`) ported from `stechstudio/laravel-zipstream` 5.15.0, providing `Create` / `Builder`, streamed HTTP downloads (`Response`) with exact `Content-Length` prediction, `AddRaw`, `AddLocalFile`, `AddFromDisk`, `AddReader`, `AddCallback`, `AddURL`, `AddDirectory`, `SaveTo`, `SaveToDisk`, `Cache`, `CacheToDisk`, `CacheWriter`, `HasCache`, `Fingerprint`, custom source resolvers (`Extend`), and lifecycle events (`ZipStreaming`, `ZipStreamed`, `ZipSizePredictionFailed`).
- Security hardening by default: Zip Slip and Windows reserved device-name rejection, `Cache-Control: private, no-store` HTTP defaults, opt-in remote HTTP fetching with SSRF/DNS-rebinding/redirect/IPv6-special-purpose filtering, root-contained non-blocking local file reads, atomic local output, O(1) bounded queue metadata and raw byte budgets, and fuzz targets.
- Conformance suite verified against 50 shared PHP parity fixtures covering 34 ported abilities and 6 documented differences from PHP (entry-name validation, private HTTP cache headers and opt-in core headers, MS-DOS year 2107 upper bound, opt-in remote HTTP with SSRF guards, Laravel storage disks instead of standalone `s3://` URIs, and in-process streaming without PHP's external sidecar handoff).
