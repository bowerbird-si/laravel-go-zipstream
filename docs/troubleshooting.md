# Troubleshooting

Diagnose common setup, header, path, size-prediction, and remote-fetching errors returned by `zipstream` and `laravelzipstream`.

## `Content-Length` header is missing on a streamed download

**Cause:** Size prediction runs only when `PredictSize` is `true`, compression is `zipstream.Store`, and every queued source reports a known size. Switching to `zipstream.Deflate`, adding a reader without `WithSourceFilesize`, or fetching an HTTP URL whose `HEAD` response omits `Content-Length` disables size prediction.

**Fix:** Keep `zipstream.Store` for pre-compressed assets (PDFs, images, videos) and supply known sizes via `WithSourceFilesize` on custom readers or callbacks.

## `zipstream.ErrInvalidFileName`

**Cause:** An archive entry name or directory name was empty after trimming leading `/`, exceeded 65,535 bytes, contained NUL or ASCII control characters, started with a Windows drive prefix (`C:`), or contained a `.` or `..` path segment.

**Fix:** Pass clean relative archive paths (such as `reports/2026/summary.pdf`) without parent segments or control bytes.

## `zipstream.ErrRemoteDisabled` or `zipstream.ErrRemoteBlocked`

**Cause:** Remote HTTP fetching is off by default (`ErrRemoteDisabled`). When enabled, `ErrRemoteBlocked` indicates a disallowed scheme (plain `http://` without `AllowInsecureHTTP`), credentials in the URL, a host outside `AllowedHosts`, a resolved private/loopback/link-local/metadata IP address, or exceeding `MaxRedirects`.

**Fix:** Opt in explicitly with `ZIPSTREAM_ALLOW_REMOTE_FILES=true` and `ZIPSTREAM_ALLOWED_REMOTE_HOSTS`, serve remote assets over HTTPS from public endpoints, and keep `AllowPrivateIPs` false in production.

## `zipstream.ErrPathNotAllowed` or `zipstream.ErrFileNotReadable`

**Cause:** A local file path fell outside `AllowedRoots`, contained a `..` segment, or pointed to a symlink, directory, FIFO, socket, or device node rather than a regular file.

**Fix:** Store export files inside your configured `AllowedRoots` directories or use `AddFromDisk` with a `go.laravel.com/storage` disk.

## `zipstream.ErrFileSizeIncorrect`

**Cause:** A source ended before its declared `ExactSize`, an auto-probed remote HTTP response sent more bytes than its `HEAD` `Content-Length` reported, or a source changed length between two-pass header calculation and output. Note that a local regular file that grows after size prediction is archived up to its predicted length rather than failing.

**Fix:** Stream immutable files or snapshots when using `PredictSize: true`, or disable size prediction for files that may shrink or change while streaming.

## `zipstream.ErrStreamNotSeekable`

**Cause:** `EnableZeroHeader` was set to `false` (or `ModeSimulateLax` needed to measure an entry without a known size) with a non-seekable source such as an `HTTPFile`, `DiskFile`, or non-seekable reader/callback.

**Fix:** Keep `EnableZeroHeader: true` for non-seekable sources, or pass an `io.ReadSeeker` / `LocalFile` / `RawFile`.

## `zipstream.ErrSimulationFileUnknown`

**Cause:** `ModeSimulateStrict` or `Builder.PredictSize` was called with a `Deflate` entry or a reader/callback whose size is unknown.

**Fix:** Use `zipstream.Store` with `ExactSize` / `WithSourceFilesize`, or use `ModeSimulateLax` on seekable readers.

## `zipstream.ErrDOSTimeOverflow`

**Cause:** An entry's modification timestamp is earlier than `1980-01-01 00:00:00 UTC` or later than year `2107`, which the ZIP MS-DOS timestamp format cannot represent.

**Fix:** Pass a valid timestamp via `zipstream.LastModified` or `laravelzipstream.WithSourceLastModified`.

## `zipstream.ErrLimitExceeded` or `zipstream.ErrOverflow`

**Cause:** The archive exceeded `MaxEntries`, `MaxCentralDirectoryBytes`, `MaxArchiveBytes`, or `RemotePolicy.MaxFileSize` (`ErrLimitExceeded`), or exceeded ZIP32 limits (`> 4 GiB` or `>= 65,535` entries) while `EnableZip64` was set to `false` (`ErrOverflow`).

**Fix:** Keep `EnableZip64: true` for large archives and raise resource limits only to values your deployment can support.

## `laravelzipstream.ErrUnsupportedSource` or `laravelzipstream.ErrUnsupportedDisk`

**Cause:** Passing a standalone `s3://` URI to `Builder.Add` returns `ErrUnsupportedSource`. Calling `AddFromDisk`, `SaveToDisk`, or `CacheToDisk` with an unregistered disk name or outside a Laravel application context returns `ErrUnsupportedDisk`.

**Fix:** Register the disk in `config.Filesystems.Disks` and use `AddFromDisk` / `AddFromDiskInstance`.

## `laravelzipstream.ErrFilenameMissing`

**Cause:** Calling `AddRaw`, `AddReader`, `AddCallback`, or `AddURL` (on a root URL with no path filename) without supplying a non-empty `zipPath`.

**Fix:** Provide an explicit archive entry name (such as `"export.csv"`).

## `laravelzipstream.New` fails at application startup

**Cause:** A `ZIPSTREAM_*` environment variable has an invalid value (such as an unknown `ZIPSTREAM_CONFLICT_STRATEGY`), `DeflateLevel` is outside `0..9`, `AllowedRoots` contains an empty entry, or `RemotePolicy.AllowPrivateIPs` is set on the Laravel adapter.

**Fix:** Correct the environment variable or configuration callback; startup fails closed intentionally on invalid settings.
