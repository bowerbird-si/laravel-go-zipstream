# Threat model

`laravel-go-zipstream` builds and streams ZIP and ZIP64 archives on the fly from raw bytes, readers, local files, Laravel storage disks, and (only when explicitly opted in) remote HTTP URLs, optionally predicting the final archive size for `Content-Length` and teeing a copy to a cache target.

## Trust boundaries

| Trusted | Untrusted |
| --- | --- |
| Application configuration (`zipstream.Config`, `laravelzipstream.Config`, storage disks, `AllowedRoots`, `RemotePolicy`, resource limits) | Archive entry names (`fileName` / `zipPath`), archive and entry comments, archive download names (`outputName`), and file contents supplied by users or external systems |
| Local regular files inside configured roots and configured `go.laravel.com/storage` disks | Remote HTTP servers, redirect targets, DNS responses, `Content-Length` headers, and response bodies when remote URL fetching is explicitly enabled |

Adversaries:

- A user who controls archive entry names, download filenames, or metadata trying to produce a Zip Slip archive (`../` traversal, drive prefixes, absolute paths, or NUL/control bytes) or inject HTTP response headers (`\r\n`).
- An attacker influencing a source URL trying to reach loopback, private networks, cloud metadata endpoints, or arbitrary internal hosts via SSRF, DNS rebinding, or HTTP redirects.
- An attacker or misbehaving source attempting memory or descriptor exhaustion via huge entry counts, oversized central directory records, giant raw payloads, deceptive `Content-Length` headers, infinite streams, or blocking special files (FIFOs, devices, symlinks).

## Assets

- Client filesystem integrity: generated ZIP archives must never contain path-traversal segments (`..`), absolute paths, drive-letter prefixes, or control characters in entry names.
- Server network isolation: remote HTTP fetching is disabled by default; when enabled, connections must never reach loopback, private, link-local, CGNAT, multicast, or cloud metadata addresses, including through redirects or DNS rebinding.
- Server filesystem integrity: local file reads reject non-regular files (FIFOs, directories, sockets, devices) and honor `AllowedRoots` containment; local file writes (`SaveTo`, `Cache`) write atomically to a temporary file and rename into place without following symlinks at the destination.
- Server memory and worker availability: file payloads stream in bounded chunks (64 KiB default) without buffering whole files; entry count, central directory byte size, and remote response sizes are bounded; lazy callbacks close file descriptors immediately after each entry streams.
- HTTP response integrity: `Content-Disposition`, `Content-Type`, and `Content-Length` headers are sanitized against CRLF/NUL injection, and size prediction matches the exact bytes streamed.

## Threats and mitigations

| Threat | Mitigation | Where |
| --- | --- | --- |
| Zip Slip (path traversal in archive entry names) | Entry names are validated before and after character replacement: empty names, NUL bytes, ASCII control characters, Windows drive prefixes (`C:`), `.` or `..` segments across both `/` and `\` separators, trailing dots or spaces, and Windows reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `CONIN$`, `CONOUT$`, `COM1`-`9`, `LPT1`-`9`, superscript `COM¹`-`³`/`LPT¹`-`³`, and space-padded stems) are rejected with `ErrInvalidFileName`. Leading `/` is stripped and Windows-illegal characters (`\ : * ? " < > |`) are replaced with `_`. Names and comments exceeding 65,535 bytes are rejected, and serialized EOCD records are scanned after byte 4 to reject ambiguous `PK\x05\x06` signatures across length and comment bytes. | `filename.go`, `zipformat.go`, `stream.go`, `fuzz_test.go` |
| SSRF, DNS rebinding, and redirect bypass on remote URLs | Remote HTTP sources are disabled by default (`AllowRemoteURLs: false`, returning `ErrRemoteDisabled`). When opted in via `RemotePolicy`, only `https://` is permitted by default (`AllowInsecureHTTP` is false), userinfo in URLs is rejected, optional `AllowedHosts` allowlists are enforced, `Proxy` is disabled on the transport, a custom `DialContext` resolves DNS, validates every returned IP (unmapping IPv4-in-IPv6 and blocking loopback, private, link-local, CGNAT `100.64.0.0/10`, Azure virtual IP `168.63.129.16`, multicast, unspecified, documentation, and IANA IPv6 special-purpose non-globally-reachable ranges such as `2001::/23` except its globally-reachable allocations and `5f00::/16`), and dials the validated IP literal directly. The root `RemotePolicy.AllowPrivateIPs` flag is a trusted test/private-network opt-in that `laravelzipstream.Config.Validate()` rejects unconditionally. `CheckRedirect` caps hops (default 5), re-validates every target URL, drops `Referer` on every hop, and strips `Authorization` and `Cookie` on host or scheme changes. | `remote.go`, `laravelzipstream/config.go`, `fuzz_test.go` |
| Memory exhaustion from buffering files or unbounded central directory metadata | File payloads stream through a reusable chunk buffer (`ChunkSize`, default 64 KiB, bounded 4 KiB..1 MiB). Central directory records and queued builder metadata are capped in O(1) by `MaxEntries` (default 100,000) and `MaxCentralDirectoryBytes` (default 32 MiB) before mutating the queue, and `AddRaw`/`AddSource(*RawFile)` enforce `MaxRawBytes` (default 64 MiB) before retaining payloads. Optional `MaxArchiveBytes` bounds total archive size with overflow-safe `uint64` arithmetic. Remote fetches enforce `MaxFileSize` via `remoteBody` byte accounting regardless of `Content-Length`, and auto-probed `HTTPFile` bodies enforce exact length through EOF via `exactLengthReader`. | `stream.go`, `config.go`, `remote.go`, `laravelzipstream/builder.go`, `laravelzipstream/file.go` |
| Blocking or escaping via local special files and symlinks | Local file reads open the path once (with `O_NONBLOCK|O_CLOEXEC` on Unix) and check `f.Stat().Mode().IsRegular()` on the open descriptor, rejecting FIFOs, directories, sockets, and device nodes without blocking or TOCTOU races. When `AllowedRoots` is configured, reads and writes use `os.Root` containment (or canonicalized root checks). Writes (`SaveTo`, `Cache`) write to a unique temporary file in the destination directory and atomically rename on completion, cleaning up on failure. | `file_unix.go`, `file_other.go`, `output.go`, `laravelzipstream/` |
| HTTP response header injection and shared-cache leakage | `HTTPHeaders()` accepts a single UTF-8 name without controls, checks the 1024-byte limit before and after encoding, encodes `filename*=UTF-8''...` using RFC 3986 percent-encoding, emits `Cache-Control: private, no-store` (omitting `Pragma: public`) by default so shared proxies do not cache authenticated downloads, and rejects control characters in `ContentType` and `ContentDisposition`. | `headers.go`, `fuzz_test.go`, `laravelzipstream/builder.go` |
| Size-prediction mismatch or truncated archive stream | `SimulateStrict` requires `Store` compression and known exact sizes for every entry; during streaming, `ExactSize` reads at most `exactSize` bytes and returns `ErrFileSizeIncorrect` on early EOF. In Laravel HTTP responses, size prediction runs before headers are written; streaming errors after headers start abort the HTTP connection via `web.Stream` so clients detect truncation instead of accepting a corrupt archive. | `stream.go`, `laravelzipstream/builder.go` |
| Credential and URL leakage in logs and errors | Remote URL errors strip query strings and userinfo. `Config.String()`, `GoString()`, and `LogValue()` omit sensitive fields. | `remote.go`, `laravelzipstream/config.go` |

## Assumptions

- Applications that enable `AllowRemoteURLs` configure `AllowedHosts` to the specific trusted domains or object-storage endpoints they expect to fetch from.
- Applications using direct local file paths outside `go.laravel.com/storage` configure `AllowedRoots` (or validate paths before calling `AddLocalFile`).
- Downstream clients extract archives with standard ZIP/ZIP64 tools; `laravel-go-zipstream` never produces traversal entry names.

## Pre-release verification

Before releasing, run the independent `review-port` audit, the independent security review, all conformance and security tests, and the Go fuzz targets over their committed seed corpora.
