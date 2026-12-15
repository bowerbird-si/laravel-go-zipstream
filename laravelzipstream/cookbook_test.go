package laravelzipstream_test

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-zipstream"
	"github.com/bowerbird-si/laravel-go-zipstream/laravelzipstream"
)

type memoryResolver struct {
	blobs map[string][]byte
}

func (m memoryResolver) Name() string             { return "memory" }
func (m memoryResolver) Supports(src string) bool { return strings.HasPrefix(src, "memory://") }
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

func TestCookbookDiskStreamAndCache(t *testing.T) {
	exportsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(exportsDir, "2026"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportsDir, "2026", "summary.txt"), []byte("summary"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportsDir, "2026", "notes.txt"), []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportsDir, "invoice.txt"), []byte("invoice"), 0600); err != nil {
		t.Fatal(err)
	}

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
				routes.Get("/downloads/order", func(r *web.Request) *web.Response {
					return laravelzipstream.Create(r.Context(), "order-100").
						AddFromDisk("exports", "invoice.txt", "invoice.txt").
						CacheToDisk("exports", "cache/order-100.zip").
						Response()
				})
			},
		},
	}

	app := laraveltest.New(t, options)

	bundle := app.Get("/api/downloads/bundle").AssertOK()
	bundle.AssertHeader("Content-Length", strconv.Itoa(len(bundle.Body)))
	zr, err := zip.NewReader(bytes.NewReader([]byte(bundle.Body)), int64(len(bundle.Body)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 3 || zr.File[0].Name != "summary.txt" || zr.File[1].Name != "docs/notes.txt" || zr.File[2].Name != "empty-folder/" {
		t.Fatalf("unexpected bundle entries: %d", len(zr.File))
	}

	order := app.Get("/api/downloads/order").AssertOK()
	cached, err := os.ReadFile(filepath.Join(exportsDir, "cache", "order-100.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cached, []byte(order.Body)) {
		t.Fatal("cached disk archive differs from streamed response")
	}
}

func TestCookbookAtomicSaveAndEventsAndCustomResolver(t *testing.T) {
	exportRoot := t.TempDir()
	cfg := laravelzipstream.DefaultConfig()
	cfg.AllowedRoots = []string{exportRoot}
	cfg.ConflictStrategy = zipstream.ConflictRename

	size, err := laravelzipstream.NewBuilder(cfg, "export").
		SetComment("Monthly export").
		AddRaw([]byte("first"), "docs/report.txt").
		AddRaw([]byte("second"), "docs/report.txt").
		AddRaw([]byte("third"), "docs/REPORT.TXT").
		SaveTo(context.Background(), filepath.Join(exportRoot, "out"))
	if err != nil || size == 0 {
		t.Fatalf("SaveTo failed: size=%d err=%v", size, err)
	}
	saved, err := os.ReadFile(filepath.Join(exportRoot, "out", "export.zip"))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(saved), int64(len(saved)))
	if err != nil || len(zr.File) != 3 || zr.File[1].Name != "docs/report_1.txt" || zr.File[2].Name != "docs/REPORT_2.TXT" {
		t.Fatalf("unexpected renamed archive: err=%v count=%d", err, len(zr.File))
	}

	var streamingCount, streamedCount int
	var completedBytes uint64
	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{laravelzipstream.New(func(c *laravelzipstream.Config) {
			c.Resolvers = append(c.Resolvers, memoryResolver{blobs: map[string][]byte{"hello.txt": []byte("from-memory")}})
		})},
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
						Add("memory://hello.txt").
						Then(func(_ context.Context, n uint64) {
							completedBytes = n
						}).
						Response()
				})
			},
		},
	})

	res := app.Get("/api/downloads/audit").AssertOK()
	if streamingCount != 1 || streamedCount != 1 || completedBytes != uint64(len(res.Body)) {
		t.Fatalf("events/then mismatch: streaming=%d streamed=%d bytes=%d/%d", streamingCount, streamedCount, completedBytes, len(res.Body))
	}
}
