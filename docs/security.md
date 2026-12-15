# Security

Understand the trust boundaries, Zip Slip defenses, opt-in SSRF controls, local file checks, and memory bounds enforced by `laravel-go-zipstream`.

## Trust boundaries

The package treats application configuration (`zipstream.Config`, `laravelzipstream.Config`, `AllowedRoots`, `RemotePolicy`, and configured `go.laravel.com/storage` disks) as trusted, and treats archive entry names, archive/file comments, download names, and remote HTTP responses as untrusted input.

See the full [threat model](../design/threat-model.md) for the complete asset and mitigation inventory.

## Zip Slip and filename defenses

Both `zipstream.FilterFilename` and `zipstream.NormalizeZipPath` validate entry paths before replacing Windows-illegal characters:

- Empty names, NUL bytes (`\x00`), and ASCII control characters (`< 0x20` or `0x7f`) are rejected.
- Any `.` or `..` path segment across `/` or `\` separators is rejected.
- Windows drive prefixes (`C:`), trailing dots or spaces on any segment, and Windows reserved device names (`CON`, `PRN`, `AUX`, `NUL`, `CONIN$`, `CONOUT$`, `COM1`-`9`, `LPT1`-`9`, superscript `COM¹`-`³`/`LPT¹`-`³`, and space-padded stems) are rejected.
- Entry names and comments longer than 65,535 bytes are rejected, and serialized EOCD records are checked after byte 4 to reject ambiguous `PK\x05\x06` signatures across length and comment fields.
- Leading `/` characters are stripped, and remaining Windows-illegal characters (`\ : * ? " < > |`) are replaced with `_`.

When `ASCIIFilenames` is enabled, paths are re-validated after transliteration so Unicode characters that map to dots or empty segments cannot introduce traversal paths.

## Remote HTTP sources

Remote HTTP fetching is **disabled by default** (`RemotePolicy.AllowRemoteURLs == false`, `ZIPSTREAM_ALLOW_REMOTE_FILES=false`). Any attempt to add an `http://` or `https://` source without opting in fails closed with `zipstream.ErrRemoteDisabled`.

When an application opts in through `RemotePolicy`:

- Only `https://` is permitted unless `AllowInsecureHTTP` is also explicitly enabled.
- URL userinfo (`user:pass@host`) and non-HTTP schemes are rejected.
- If `AllowedHosts` is configured, requests and every redirect hop must match an exact host or dotted suffix (for example `.cdn.example.com`).
- A custom `DialContext` resolves DNS, checks every returned IP address (unmapping IPv4-in-IPv6), rejects loopback, private RFC 1918/4193, link-local, CGNAT (`100.64.0.0/10`), Azure virtual IP (`168.63.129.16`), multicast, unspecified, documentation, and IANA IPv6 special-purpose non-public ranges (`2001::/23`, `5f00::/16`, `2620:4f:8000::/48`, `100:0:0:1::/64`), and cloud metadata addresses (`169.254.169.254`, `fd00:ec2::254`, `100.100.100.200`), and dials the validated IP literal directly so DNS rebinding cannot bypass the check.
- `CheckRedirect` limits hops (`MaxRedirects`, default `5`), re-validates every redirect URL against the same policy, strips `Authorization` and `Cookie` headers on cross-host or scheme changes, and drops `Referer`.
- `Proxy` is disabled on the remote transport so environment proxy variables cannot bypass the checked dialer.
- `laravelzipstream.Config.Validate` rejects `RemotePolicy.AllowPrivateIPs = true`.
- `MaxFileSize` (default 512 MiB) is enforced both on `Content-Length` and while streaming the response body; errors redact query strings and URL credentials.

## Local file reads and atomic writes

- Direct local reads open each file once with `O_NONBLOCK|O_CLOEXEC|O_NOFOLLOW` on Unix and check `f.Stat().Mode().IsRegular()` and `os.SameFile` on the opened descriptor, preventing blocking on FIFOs, reading device nodes, or following symlinks.
- When `AllowedRoots` is set, both reads and writes enforce directory containment with `os.Root`.
- `SaveTo` and `Cache` write into a unique temporary file (`0600`) in the destination directory and rename atomically on completion, removing the temporary file if streaming fails or aborts.
- Prefer `AddFromDisk`, `SaveToDisk`, and `CacheToDisk` over raw filesystem paths when files live on a Laravel storage disk.

## Memory and archive limits

- File payloads stream through a single reusable chunk buffer (`ChunkSize`, default 64 KiB, bounded `4 KiB..1 MiB`).
- Lazy callbacks (`AddFileFromCallback`, `AddFromDisk`, `AddLocalFile`) close each source reader immediately after its entry finishes streaming.
- Central directory records and queued builder metadata are bounded by `MaxEntries` (default 100,000) and `MaxCentralDirectoryBytes` (default 32 MiB), and `Builder.AddRaw` enforces `MaxRawBytes` (default 64 MiB) before cloning payloads.
- Optional `MaxArchiveBytes` bounds total emitted archive bytes with overflow-safe `uint64` arithmetic.
- HTTP download headers default to `Cache-Control: private, no-store` (omitting `Pragma: public`) to avoid shared-cache leakage of authenticated downloads, strip `"`, `'`, `\`, `;`, `\r`, `\n`, and `\x00` from `OutputName`, and reject control bytes in `ContentType` and `ContentDisposition`.

## Application responsibilities

- Configure `AllowedHosts` whenever `AllowRemoteURLs` is enabled so downloads only contact expected origins.
- Configure `AllowedRoots` when accepting filesystem paths outside `go.laravel.com/storage`.
- Authorize every file a user requests before adding it to a `Builder`.
- Rate-limit expensive archive endpoints and set request timeouts appropriate for your largest expected download.

## Reporting a vulnerability

Report security issues privately through GitHub private vulnerability reporting as described in the [security policy](../SECURITY.md).
