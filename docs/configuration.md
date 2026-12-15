# Configuration

Configure `laravelzipstream` through `ZIPSTREAM_*` environment variables or Go callbacks passed to `laravelzipstream.New(...)`.

## Package setup

`laravelzipstream.New` reads `ZIPSTREAM_*` environment variables during `Register` and then runs each optional configure callback in order. Startup fails closed if any environment variable or option is malformed.

```go
laravelzipstream.New(func(cfg *laravelzipstream.Config) {
	cfg.ConflictStrategy = zipstream.ConflictRename
	cfg.AllowedRoots = []string{"/srv/exports"}
	cfg.MaxEntries = 20_000
})
```

## Environment variables and defaults

| Environment variable | `Config` field | Default | Notes |
| --- | --- | --- | --- |
| `ZIPSTREAM_PREDICT_SIZE` | `PredictSize` | `true` | Predicts `Content-Length` before streaming when using `Store` |
| `ZIPSTREAM_COMPRESSION_METHOD` | `CompressionMethod` | `store` | `store` or `deflate`; `deflate` disables `Content-Length` prediction |
| `ZIPSTREAM_DEFLATE_LEVEL` | `DeflateLevel` | `6` | Valid range `0` through `9` |
| `ZIPSTREAM_ASCII_FILENAMES` | `ASCIIFilenames` | `true` | Transliterates non-ASCII characters in entry paths |
| `ZIPSTREAM_CONFLICT_STRATEGY` | `ConflictStrategy` | `skip` | `skip`, `replace`, or `rename` (`_1`, `_2`, …) |
| `ZIPSTREAM_CASE_INSENSITIVE_CONFLICTS` | `CaseInsensitiveConflicts` | `true` | Treats `Report.txt` and `report.TXT` as conflicting |
| `ZIPSTREAM_ENABLE_ZIP64` | `EnableZip64` | `true` | Emits ZIP64 extra fields and 64-bit descriptors when needed |
| `ZIPSTREAM_ENABLE_ZERO_HEADER` | `EnableZeroHeader` | `true` | Streams entries in one pass using data descriptors; `false` requires seekable sources (`RawFile`, `LocalFile`, `DiskFile`, or a seekable reader/callback) |
| `ZIPSTREAM_ALLOWED_ROOTS` | `AllowedRoots` | empty | Comma-separated directories confining direct local reads and writes |
| `ZIPSTREAM_ALLOW_REMOTE_FILES` | `RemotePolicy.AllowRemoteURLs` | `false` | Remote HTTP fetching is off by default |
| `ZIPSTREAM_ALLOW_INSECURE_HTTP` | `RemotePolicy.AllowInsecureHTTP` | `false` | Permits plain `http://` only when remote files are also enabled |
| `ZIPSTREAM_ALLOWED_REMOTE_HOSTS` | `RemotePolicy.AllowedHosts` | empty | Comma-separated host allowlist (exact host or `.domain` suffix) |
| `ZIPSTREAM_REMOTE_MAX_FILE_SIZE` | `RemotePolicy.MaxFileSize` | `536870912` | Per-file remote response cap in bytes (512 MiB) |
| `ZIPSTREAM_MAX_RAW_BYTES` | `MaxRawBytes` | `67108864` | Aggregate in-memory byte cap for `AddRaw` (64 MiB) |

## Resource bounds

The core `zipstream.Config` and adapter `laravelzipstream.Config` enforce bounded memory and archive limits:

| Field | Default | Purpose |
| --- | --- | --- |
| `ChunkSize` | `65536` (64 KiB) | Single reusable streaming buffer, bounded to `4 KiB..1 MiB` |
| `MaxEntries` | `100000` | Caps total entries in one archive |
| `MaxCentralDirectoryBytes` | `33554432` (32 MiB) | Caps in-memory central directory bytes held until `Finish` |
| `MaxArchiveBytes` | `0` (unlimited) | Optional hard cap on total emitted archive bytes |
| `MaxRawBytes` | `67108864` (64 MiB) | Caps aggregate in-memory bytes retained by `Builder.AddRaw` |

## Core engine defaults vs adapter defaults

The root `zipstream.DefaultConfig()` mirrors `maennchen/zipstream-php` (`DefaultCompressionMethod: zipstream.Deflate`, `DefaultDeflateLevel: 6`, `EnableZip64: true`, `DefaultEnableZeroHeader: true`).

The Laravel adapter `laravelzipstream.DefaultConfig()` mirrors `stechstudio/laravel-zipstream` (`CompressionMethod: zipstream.Store`, `PredictSize: true`, `ASCIIFilenames: true`, `ConflictStrategy: zipstream.ConflictSkip`, `CaseInsensitiveConflicts: true`).

## Per-archive overrides

Individual builders can override defaults without mutating application state:

```go
zip := laravelzipstream.Create(r.Context(), "archive").
	SetCompressionMethod(zipstream.Deflate).
	SetPredictSize(false).
	SetASCIIFilenames(false).
	SetConflictStrategy(zipstream.ConflictRename).
	SetCaseInsensitiveConflicts(false)
```

Read [Security](security.md) before enabling `ZIPSTREAM_ALLOW_REMOTE_FILES` or configuring `AllowedRoots`.
