# Migrating from PHP

This page lists each stechstudio/laravel-zipstream call and its Go equivalent, for code moving from PHP.

| PHP | Go |
| --- | --- |
| `Zip::create($name)` | `laravelzipstream.Create(ctx, name)` |
| `$zip->addRaw($data, $zipPath)` | `builder.AddRaw(data, zipPath)` |
| `$zip->add($path)` | `builder.Add(path)` |
| `$zip->addFromDisk($disk, $path)` | `builder.AddFromDisk(diskName, path)` |
| `$zip->response()` | `builder.Response()` |
| `$zip->cache($path)->saveTo($dir)` | `builder.Cache(path).SaveTo(ctx, dir)` |
| `$zip->saveToDisk($disk, $dir)` | `builder.SaveToDisk(ctx, diskName, dir)` |
| `Zip::extend($fileClass)` | `laravelzipstream.Extend(ctx, resolver)` |

## Differences from PHP

- Entry-name checks reject traversal segments, drive prefixes, and control bytes with
  `zipstream.ErrInvalidFileName`. Leading slashes are removed. ASCII conversion covers common
  transliterations.
- Remote sources require `ZIPSTREAM_ALLOW_REMOTE_FILES=true`. Set `ZIPSTREAM_ALLOWED_REMOTE_HOSTS` to
  limit the hosts the adapter can fetch. HTTPS is required unless you enable
  `ZIPSTREAM_ALLOW_INSECURE_HTTP`. Each connection and redirect is checked against the remote policy.
- Add S3 objects through a configured disk with `AddFromDisk`. A standalone `s3://` source returns
  `laravelzipstream.ErrUnsupportedSource`.
- Downloads stream inside the Laravel process. Use `Then` or the streaming events for local lifecycle
  hooks. The Go adapter has no PHP handoff service, callback route, or Artisan commands.
- Deflate uses Go's encoder. Expect matching extracted data and CRC32, with compressed bytes and sizes
  that can differ from PHP.
