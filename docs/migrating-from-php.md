# Migrating from PHP

Map `stechstudio/laravel-zipstream` 5.15.0 and `maennchen/zipstream-php` 3.2.2 code, configuration keys, events, and exceptions to `laravel-go-zipstream`.

## Quick comparison

Before (PHP):

```php
use STS\ZipStream\Facades\Zip;

return Zip::create('package.zip')
    ->addFromDisk('exports', '2026/summary.pdf', 'summary.pdf')
    ->addRaw('hello', 'hello.txt')
    ->cacheToDisk('exports', 'cache/package.zip')
    ->then(fn ($builder, $zip, $size) => logger()->info("Sent {$size} bytes"));
```

After (Go):

```go
return laravelzipstream.Create(r.Context(), "package.zip").
	AddFromDisk("exports", "2026/summary.pdf", "summary.pdf").
	AddRaw([]byte("hello"), "hello.txt").
	CacheToDisk("exports", "cache/package.zip").
	Then(func(_ context.Context, size uint64) {
		slog.Info("sent zip", "bytes", size)
	}).
	Response()
```

## API and configuration mapping

| PHP (`stechstudio/laravel-zipstream` / `maennchen/zipstream-php`) | Go (`laravelzipstream` / `zipstream`) |
| --- | --- |
| `Zip::create($name)` | `laravelzipstream.Create(r.Context(), name)` |
| `Builder::add($source, $zipPath)` | `Builder.Add(source, zipPath)` (or typed `AddLocalFile`, `AddURL`) |
| `Builder::addRaw($content, $zipPath)` | `Builder.AddRaw(data, zipPath, opts...)` |
| `Builder::addFromDisk($disk, $path, $zipPath)` | `Builder.AddFromDisk(diskName, path, zipPath)` or `AddFromDiskInstance(disk, path, zipPath)` |
| `Builder::addDirectory($name)` | `Builder.AddDirectory(name)` |
| `Builder::has($zipPath)` | `Builder.Has(zipPath)` |
| `Builder::setName($name)` / `getOutputName()` | `Builder.SetName(name)` / `OutputName()` |
| `Builder::setComment($c)` / `getComment()` | `Builder.SetComment(c)` / `Comment()` |
| `Builder::setMeta($m)` / `getMeta()` | `Builder.SetMeta(m)` / `Meta()` |
| `Builder::getFingerprint()` | `Builder.Fingerprint(ctx)` |
| `Builder::getFinalSize()` | `Builder.FinalSize()` |
| `Builder::canPredictZipSize()` | `Builder.CanPredictSize(ctx)` / `PredictSize(ctx)` |
| `Builder::response()` / `toResponse($req)` | `Builder.Response()` |
| `Builder::saveTo($dir)` / `saveToDisk($disk, $dir)` | `Builder.SaveTo(ctx, dir)` / `SaveToDisk(ctx, disk, dir)` |
| `Builder::cache($path)` / `cacheToDisk($disk, $path)` / `hasCache()` | `Builder.Cache(path)` / `CacheToDisk(disk, path)` / `CacheWriter(w)` / `HasCache()` |
| `Builder::then($fn)` | `Builder.Then(fn)` |
| `Zip::extend($class)` | `laravelzipstream.Extend(ctx, resolver)` or `Config.Resolvers` |
| `ZipStreaming`, `ZipStreamed`, `ZipSizePredictionFailed` | `laravelzipstream.ZipStreaming`, `ZipStreamed`, `ZipSizePredictionFailed` |
| `new ZipStream(...)` / `addFileFromPsr7Stream` / `flushOutput` | `zipstream.New(w, opts...)` / `AddFileFromReader` / `AddFileFromCallback` / `WithFlushOutput(true)` |
| `OperationMode::NORMAL` / `SIMULATE_STRICT` / `SIMULATE_LAX` | `zipstream.ModeNormal` / `ModeSimulateStrict` / `ModeSimulateLax` |
| `CompressionMethod::STORE` / `DEFLATE` | `zipstream.Store` / `zipstream.Deflate` |
| `FilenameMissingException` | `laravelzipstream.ErrFilenameMissing` |
| `DosTimeOverflowException` | `zipstream.ErrDOSTimeOverflow` |
| `FileSizeIncorrectException` | `zipstream.ErrFileSizeIncorrect` |
| `SimulationFileUnknownException` | `zipstream.ErrSimulationFileUnknown` |
| `OverflowException` | `zipstream.ErrOverflow` |
| `StreamNotSeekableException` | `zipstream.ErrStreamNotSeekable` |

## Deliberate differences from PHP

### Entry-name traversal checks (`core.entry_name_sanitization`)

`zipstream.FilterFilename` and `zipstream.NormalizeZipPath` strip leading `/` and replace Windows-illegal characters (`\ : * ? " < > |`) with `_`, and reject empty names, `.` or `..` segments across `/` and `\`, Windows drive prefixes (`C:`), trailing dots or spaces, Windows reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `CONIN$`, `CONOUT$`, `COM1`-`9`, `LPT1`-`9`, superscript `COM¹`-`³`/`LPT¹`-`³`, and space-padded stems), NUL bytes, and ASCII control characters with `zipstream.ErrInvalidFileName`. Normalize or validate user-supplied paths before passing them to the builder.

### Private HTTP cache headers (`core.http_headers`)

`zipstream.HTTPHeaders` and `Builder.Response()` default to `Cache-Control: private, no-store` and omit `Pragma: public` so shared caches do not store authenticated downloads, and the core `zipstream.New` requires opting in to `WithSendHTTPHeaders(true)` (while `Builder.Response()` always sets HTTP headers). Override caller-controlled response headers such as `Cache-Control`, `Content-Type`, or `Content-Disposition` via `Response().WithHeader(...)` when needed (`Content-Length` is set from the predicted archive size whenever size prediction succeeds).

### MS-DOS timestamp upper bound (`core.dos_timestamp`)

`DateTimeToDOSTime` matches PHP for timestamps from `1980-01-01 00:00:00 UTC` through `2107-12-31 23:59:59`, and returns `zipstream.ErrDOSTimeOverflow` for years after `2107` instead of overflowing the 7-bit MS-DOS year field.

### Go-idiomatic builder and core API differences

- **Initial file lists and PSR-7 streams:** Pass entries fluently with `Add`, `AddRaw`, `AddLocalFile`, `AddFromDisk`, `AddReader`, and `AddCallback` instead of PHP associative arrays or PSR-7 `StreamInterface`. Writable targets use `io.Writer` (`WriteTo`) and `io.WriteCloser` (`CacheWriter`).
- **ASCII transliteration and fingerprints:** `ToASCII` covers a standard-library subset of Latin, Greek, and Cyrillic transliterations. `Builder.Fingerprint` matches PHP's MD5 algorithm for raw/local entries and scalar metadata, breaking ties on equal metadata values by key and using `diskName:sourcePath` keys for `DiskFile` entries; for security-sensitive shared cache keys, include authorization scope and content digests rather than relying on the compatibility fingerprint alone.

### Remote HTTP sources (`builder.add_remote_http`)

Remote HTTP/HTTPS sources are disabled by default (`ZIPSTREAM_ALLOW_REMOTE_FILES=false`). Calling `AddURL` or `Add("https://...", ...)` without opting in fails with `zipstream.ErrRemoteDisabled`. To fetch remote URLs, enable `RemotePolicy.AllowRemoteURLs` (and set `AllowedHosts`) as shown in [Security](security.md#remote-http-sources).

### S3 objects (`source.standalone_s3_uri`)

Standalone `s3://bucket/key` URIs are rejected by the default factory with `laravelzipstream.ErrUnsupportedSource`. Configure an S3 disk in `go.laravel.com/config.Filesystems` and use `AddFromDisk`, `SaveToDisk`, and `CacheToDisk` instead.

### In-process streaming without sidecar handoff (`handoff.external_server_and_commands`)

Go streams downloads directly in-process in goroutines with bounded memory, so PHP's external sidecar `handoff()` server, signed callback route, `ZipHandedOff`/`ZipHandoffComplete` events, and `zipstream:install`/`serve`/`reload`/`status`/`handoff-check` commands are omitted. Return `Builder.Response()` directly from your route handler.

### Deflate byte streams

Uncompressed (`Store`) archives match `maennchen/zipstream-php` 3.2.2 headers, data descriptors, and exact byte lengths. Compressed (`Deflate`) entries use Go's standard library `compress/flate` encoder, so compressed payloads can differ in byte length from PHP's zlib while extracting to identical bytes and CRC-32 values.

## Go download names and metadata

Use a single UTF-8 filename such as `report.zip`. Go rejects control characters and path separators. The name must fit in 1024 bytes both before and after percent encoding. PHP strips line breaks from the name.

`Fingerprint` accepts up to 16,384 metadata elements across all collections and 1 MiB of PHP-serialized metadata. Exceeding either limit returns `zipstream.ErrLimitExceeded`. For a shared cache, have the application include its authorization scope and the digest of each input in the cache key. The builder cannot infer access rights or reread a one-use source.

Only use `DiskFile` with trusted local disks containing regular files. The framework opens a local file before checking its type. Use `LocalFile` with configured roots when you need the package's regular-file checks. For file and disk errors, inspect the cause with `errors.Is` or `errors.As`.
