# laravel-go-zipstream

Go port of [`stechstudio/laravel-zipstream`](https://github.com/stechstudio/laravel-zipstream) and [`maennchen/zipstream-php`](https://github.com/maennchen/ZipStream-PHP): streaming ZIP and ZIP64 downloads with `Content-Length` prediction for Laravel for Go.

It streams ZIP archives directly to HTTP responses, files, or `go.laravel.com/storage` disks with bounded memory using a standard-library-only core engine (`zipstream`) and a Laravel for Go adapter (`laravelzipstream`).

| If you want to… | Read |
| --- | --- |
| Install the package and stream your first ZIP download | [Getting started](getting-started.md) |
| Configure compression, conflicts, limits, roots, and remote policy | [Configuration](configuration.md) |
| Follow end-to-end recipes for disks, caching, events, and custom sources | [Cookbook](cookbook.md) |
| Map PHP config keys, builder methods, and exceptions to Go | [Migrating from PHP](migrating-from-php.md) |
| Diagnose missing headers, path rejections, or size errors | [Troubleshooting](troubleshooting.md) |
| Review trust boundaries, Zip Slip defenses, and SSRF controls | [Security](security.md) |

See the [README](../README.md#differences-from-php) for the summary of every deliberate difference from PHP.

Community package, not affiliated with Laravel.
