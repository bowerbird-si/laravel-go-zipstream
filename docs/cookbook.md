# Cookbook

End-to-end recipes for streaming downloads from Laravel storage disks, teeing cache copies, saving archives atomically, observing lifecycle events, and registering custom file sources.

## Stream a download from a storage disk

**Goal:** Serve files stored on a configured `go.laravel.com/storage` disk (local or S3) as a single streamed ZIP download with a predicted `Content-Length` header.

**Setup:** Register `laravelzipstream.New()` alongside your configured `config.Filesystems` disks.

```go
options := laravel.Options{
	Configure: func(cfg *config.Config, _ *config.Env) {
		cfg.Filesystems.Disks["exports"] = config.LocalDisk{Root: exportsDir}
	},
	Packages: []laravel.Package{laravelzipstream.New()},
	Routes: laravel.Routes{
		API: func(routes *routing.Router, _ *config.Config) {
			routes.Get("/downloads/bundle", func(r *web.Request) *web.Response {
				return laravelzipstream.Create(r.Context(), "bundle").
					AddFromDisk("exports", "2026/summary.txt", "summary.txt").
					AddFromDisk("exports", "2026/notes.txt", "docs/notes.txt").
					AddDirectory("empty-folder").
					Response()
			})
		},
	},
}
```

**How it works and pitfalls:** `AddFromDisk` stats each object to obtain its size and modification time, predicts the total archive length using `zipstream.ModeSimulateStrict`, sets `Content-Length` before HTTP 200 headers are committed, and then streams each file lazily through `Disk.ReadStream`. If a file is missing on the disk, `Response()` fails before sending 200 OK.

## Stream a download while caching a copy to disk

**Goal:** Stream an archive to the client and simultaneously write an identical cached copy to a storage disk so subsequent requests can serve the cached file directly.

**Setup:** Configure a storage disk (local or S3) and call `CacheToDisk` before `Response()`.

```go
routes.Get("/downloads/order", func(r *web.Request) *web.Response {
	return laravelzipstream.Create(r.Context(), "order-100").
		AddFromDisk("exports", "invoice.txt", "invoice.txt").
		CacheToDisk("exports", "cache/order-100.zip").
		Response()
})
```

**How it works and pitfalls:** The cache destination is opened lazily when streaming begins, never before. Bytes are teed through `io.Pipe` into `Disk.WriteStream` while streaming to the client. If streaming fails midway, the tee aborts so a partial archive is not committed.

## Save an archive atomically with conflict renaming

**Goal:** Build a ZIP file on local disk from multiple sources that share a filename without overwriting earlier entries or exposing a half-written file.

**Setup:** Configure `AllowedRoots` to confine reads and writes, and set `ConflictRename`.

```go
cfg := laravelzipstream.DefaultConfig()
cfg.AllowedRoots = []string{exportRoot}
cfg.ConflictStrategy = zipstream.ConflictRename

size, err := laravelzipstream.NewBuilder(cfg, "export").
	SetComment("Monthly export").
	AddRaw([]byte("first"), "docs/report.txt").
	AddRaw([]byte("second"), "docs/report.txt").
	AddRaw([]byte("third"), "docs/REPORT.TXT").
	SaveTo(ctx, filepath.Join(exportRoot, "out"))
```

**How it works and pitfalls:** With `CaseInsensitiveConflicts: true` (the default), the three entries are written as `docs/report.txt`, `docs/report_1.txt`, and `docs/REPORT_2.TXT`. `SaveTo` writes into a temporary file next to the target inside `AllowedRoots` and atomically renames it to `export.zip` on success.

## Observe streaming lifecycle events and completion hooks

**Goal:** Record audit logs or clean up temporary inputs when an archive begins streaming and after all bytes have been sent.

**Setup:** Register `laravel.Listen` listeners for `laravelzipstream.ZipStreaming` and `laravelzipstream.ZipStreamed`, and attach a `Then` callback on the builder.

```go
var streamingCount, streamedCount int
var completedBytes uint64

options := laravel.Options{
	Packages: []laravel.Package{laravelzipstream.New()},
	Listeners: []laravel.Listener{
		laravel.Listen(func(_ context.Context, _ laravelzipstream.ZipStreaming) error {
			streamingCount++
			return nil
		}),
		laravel.Listen(func(_ context.Context, _ laravelzipstream.ZipStreamed) error {
			streamedCount++
			return nil
		}),
	},
	Routes: laravel.Routes{
		API: func(routes *routing.Router, _ *config.Config) {
			routes.Get("/downloads/audit", func(r *web.Request) *web.Response {
				return laravelzipstream.Create(r.Context(), "audit").
					SetMeta(map[string]any{"batch": "nightly"}).
					AddRaw([]byte("ok"), "status.txt").
					Then(func(_ context.Context, size uint64) {
						completedBytes = size
					}).
					Response()
			})
		},
	},
}
```

**How it works and pitfalls:** `ZipStreaming` fires once before archive bytes are written, carrying `PredictedSize` when prediction succeeded. `ZipStreamed` and `Then` run only after `Finish` succeeds and any cache target has closed cleanly.

## Register a custom file source with `Extend`

**Goal:** Resolve a custom source scheme (such as `memory://`) through `Builder.Add` without modifying the built-in resolvers.

**Setup:** Implement `laravelzipstream.SourceResolver` and register it via `Config.Resolvers` or `laravelzipstream.Extend`.

```go
type memoryResolver struct {
	blobs map[string][]byte
}

func (m memoryResolver) Name() string               { return "memory" }
func (m memoryResolver) Supports(src string) bool   { return strings.HasPrefix(src, "memory://") }
func (m memoryResolver) Make(src, zipPath string) (laravelzipstream.Source, error) {
	key := strings.TrimPrefix(src, "memory://")
	data, ok := m.blobs[key]
	if !ok {
		return nil, zipstream.ErrFileNotFound
	}
	if zipPath == "" {
		zipPath = key
	}
	return laravelzipstream.NewRawFile(data, zipPath)
}
```

**How it works and pitfalls:** Custom resolvers are prepended ahead of built-in resolvers, matching PHP's `Factory::extend`. Duplicate registrations with the same `Name()` are ignored. All recipes above are compile- and behavior-tested in [`laravelzipstream/cookbook_test.go`](../laravelzipstream/cookbook_test.go).
