package laravelzipstream

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

func newTestApp(t *testing.T, routes func(*routing.Router, *config.Config), configure func(*Config), listeners ...laravel.Listener) *laraveltest.Client {
	t.Helper()
	root := t.TempDir()
	return laraveltest.New(t, laravel.Options{
		Packages:  []laravel.Package{New(configure)},
		Routes:    laravel.Routes{API: routes},
		Listeners: listeners,
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Disks["archives"] = config.LocalDisk{Root: root}
		},
	})
}

func listen[T any](t *testing.T, events *[]any, _ T) laravel.Listener {
	t.Helper()
	return laravel.Listen(func(_ context.Context, value T) error {
		*events = append(*events, value)
		return nil
	})
}

func readZIP(t *testing.T, data []byte, name, want string) *zip.File {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 1 || r.File[0].Name != name {
		t.Fatalf("unexpected ZIP entries: %+v", r.File)
	}
	f := r.File[0]
	stream, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(stream)
	if err := errors.Join(err, stream.Close()); err != nil || string(body) != want {
		t.Fatalf("ZIP entry %q = %q, want %q: %v", name, body, want, err)
	}
	return f
}

func TestBuilderHTTPResponse(t *testing.T) {
	var started, finished []any
	app := newTestApp(t, func(r *routing.Router, _ *config.Config) {
		r.Get("/archive", func(r *web.Request) *web.Response {
			return Create(r.Context(), "daily report").SetMeta(map[string]any{"batch": 7}).
				AddRaw([]byte("report body"), "report.txt").Response()
		})
		r.Get("/bad-archive", func(r *web.Request) *web.Response {
			return Create(r.Context(), "bad").AddRaw([]byte("x"), "../escape.txt").Response()
		})
		r.Get("/bad-entry-options", func(r *web.Request) *web.Response {
			return Create(r.Context(), "bad").SetPredictSize(false).
				AddRaw([]byte("x"), "valid.txt", WithSourceComment(strings.Repeat("x", 65536))).Response()
		})
	}, nil, listen(t, &started, ZipStreaming{}), listen(t, &finished, ZipStreamed{}))

	response := app.Get("/api/archive").AssertOK().
		AssertHeader("Content-Disposition", "attachment; filename*=UTF-8''daily%20report.zip").
		AssertHeader("Content-Type", "application/x-zip").
		AssertHeader("Cache-Control", "private, no-store").
		AssertHeader("Content-Transfer-Encoding", "binary").
		AssertHeader("X-Accel-Buffering", "no").
		AssertHeaderMissing("Pragma")
	response.AssertHeader("Content-Length", strconv.Itoa(len(response.Body)))
	readZIP(t, []byte(response.Body), "report.txt", "report body")
	if len(started) != 1 || len(finished) != 1 {
		t.Fatalf("streaming events: %v, streamed: %v", started, finished)
	}
	before, after := started[0].(ZipStreaming), finished[0].(ZipStreamed)
	if !before.HasPredictedSize || before.PredictedSize != uint64(len(response.Body)) ||
		before.OutputName != "daily report.zip" || before.Meta["batch"] != 7 || before.FileCount != 1 ||
		after.Size != before.PredictedSize || after.OutputName != before.OutputName ||
		after.Meta["batch"] != 7 || after.FileCount != 1 {
		t.Fatalf("event values: %+v, %+v", before, after)
	}
	app.Get("/api/bad-archive").AssertStatus(http.StatusInternalServerError)
	app.Get("/api/bad-entry-options").AssertStatus(http.StatusInternalServerError)
	if len(started) != 1 || len(finished) != 1 {
		t.Fatal("invalid responses dispatched streaming events")
	}
}

func TestBuilderDiskStorage(t *testing.T) {
	app := newTestApp(t, nil, nil)
	ctx := app.Context()
	disk := storage.From(ctx).Disk("archives")
	if err := disk.Put(ctx, "input/facts.txt", []byte("disk data")); err != nil {
		t.Fatal(err)
	}
	b := Create(ctx, "storage").AddFromDisk("archives", "input/facts.txt").
		CacheToDisk("archives", "cache/object.zip")
	if _, err := disk.Stat(ctx, "cache/object.zip"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disk cache opened early: %v", err)
	}
	n, err := b.SaveToDisk(ctx, "archives", "saved")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := disk.Get(ctx, "saved/storage.zip")
	if err != nil {
		t.Fatal(err)
	}
	cached, err := disk.Get(ctx, "cache/object.zip")
	if err != nil || !bytes.Equal(saved, cached) || uint64(len(saved)) != n {
		t.Fatalf("saved %d, cached %d, reported %d: %v", len(saved), len(cached), n, err)
	}
	readZIP(t, saved, "facts.txt", "disk data")
	b = NewBuilder(DefaultConfig(), "instance").AddFromDiskInstance(disk, "input/facts.txt", "custom.txt").
		CacheToDiskInstance(disk, "cache/instance.zip")
	n, err = b.SaveToDiskInstance(ctx, disk, "saved")
	if err != nil || n != b.FinalSize() {
		t.Fatalf("instance save: %d, %v", n, err)
	}
	content, err := disk.Get(ctx, "cache/instance.zip")
	if err != nil {
		t.Fatal(err)
	}
	readZIP(t, content, "custom.txt", "disk data")
	if err := Create(ctx, "").AddFromDisk("unknown", "x").Err(); !errors.Is(err, ErrUnsupportedDisk) {
		t.Fatalf("unknown disk: %v", err)
	}
}

func TestBuilderCacheAbortsAndPredictionFailureEvent(t *testing.T) {
	dir := t.TempDir()
	var failures, completed []any
	app := newTestApp(t, nil, func(c *Config) { c.AllowedRoots = []string{dir} },
		listen(t, &failures, ZipSizePredictionFailed{}), listen(t, &completed, ZipStreamed{}))
	ctx := app.Context()
	cache := filepath.Join(dir, "cache", "failed.zip")
	var called bool
	b := Create(ctx, "failed").Cache(cache).
		Then(func(context.Context, uint64) { called = true }).
		AddCallback(func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("short")), nil
		}, "x.txt", WithSourceFilesize(50))
	if _, err := os.Stat(filepath.Dir(cache)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache opened early: %v", err)
	}
	n, err := b.PredictSize(ctx)
	if err != nil || n == 0 {
		t.Fatalf("prediction: %d, %v", n, err)
	}
	if _, err := b.SaveTo(ctx, dir); !errors.Is(err, zipstream.ErrFileSizeIncorrect) {
		t.Fatalf("short file: %v", err)
	}
	if leftovers, err := os.ReadDir(filepath.Dir(cache)); err != nil || len(leftovers) != 0 {
		t.Fatalf("cache cleanup: %v, %v", leftovers, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "failed.zip")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed output was published: %v", err)
	}
	if len(failures) != 1 || len(completed) != 0 || called || b.FinalSize() != 0 {
		t.Fatalf("failed output signaled success: fail=%v, completed=%v, called=%t", failures, completed, called)
	}
	failure := failures[0].(ZipSizePredictionFailed)
	if failure.Expected != n || failure.Actual == 0 || failure.Actual >= n ||
		failure.OutputName != "failed.zip" || !errors.Is(failure.Err, zipstream.ErrFileSizeIncorrect) {
		t.Fatalf("prediction failure event: %+v", failure)
	}
	if _, err := Create(ctx, "prediction").AddReader(strings.NewReader("unknown"), "x").PredictSize(ctx); !errors.Is(err, zipstream.ErrSimulationFileUnknown) {
		t.Fatalf("unknown size error: %v", err)
	}
	if len(failures) != 2 || failures[1].(ZipSizePredictionFailed).Expected != 0 {
		t.Fatalf("missing preparation failure event: %v", failures)
	}

	disk := storage.From(ctx).Disk("archives")
	if err := disk.Put(ctx, "cache/existing.zip", []byte("previous cache")); err != nil {
		t.Fatal(err)
	}
	failed := Create(ctx, "disk-fail").CacheToDiskInstance(disk, "cache/existing.zip").
		AddReader(strings.NewReader("short"), "x.txt", WithSourceFilesize(50))
	if _, err := failed.SaveToDiskInstance(ctx, disk, "saved"); !errors.Is(err, zipstream.ErrFileSizeIncorrect) {
		t.Fatalf("disk stream failure: %v", err)
	}
	if cached, err := disk.Get(ctx, "cache/existing.zip"); err != nil || string(cached) != "previous cache" {
		t.Fatalf("disk cache changed after failure: %q, %v", cached, err)
	}
	if _, err := disk.Stat(ctx, "saved/disk-fail.zip"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed disk output was published: %v", err)
	}
}

func TestBuilderFileOptions(t *testing.T) {
	modified := time.Date(2026, 1, 15, 12, 30, 44, 0, time.UTC)
	src, err := NewRawFile([]byte("prefix ignored"), "x.txt", WithSourceLastModified(modified),
		WithSourceComment("entry comment"), WithSourceCompression(zipstream.Deflate))
	if err != nil {
		t.Fatal(err)
	}
	src.SetFilesize(6)
	b := NewBuilder(DefaultConfig(), "").AddSource(src)
	if b.CanPredictSize(t.Context()) {
		t.Fatal("per-file deflate was predicted")
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(t.Context(), &out); err != nil {
		t.Fatal(err)
	}
	f := readZIP(t, out.Bytes(), "x.txt", "prefix")
	if f.Method != zip.Deflate || f.Comment != "entry comment" || !f.Modified.Equal(modified) || !src.HasKnownFilesize() {
		t.Fatalf("file options: %+v", f.FileHeader)
	}
}

type testResolver struct{ payload string }

func (r *testResolver) Name() string           { return "fixture" }
func (r *testResolver) Supports(s string) bool { return strings.HasPrefix(s, "virtual://") }
func (r *testResolver) Make(_, name string) (Source, error) {
	return NewRawFile([]byte(r.payload), name)
}

func TestBuilderCustomResolver(t *testing.T) {
	app := newTestApp(t, nil, nil)
	ctx := app.Context()
	b := Create(ctx, "")
	if err := Extend(ctx, &testResolver{"resolved"}); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if err := Extend(ctx, &testResolver{"duplicate"}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if err := Extend(ctx, (*testResolver)(nil)); !errors.Is(err, zipstream.ErrInvalidConfig) {
		t.Fatalf("nil resolver: %v", err)
	}
	var output bytes.Buffer
	if _, err := b.Add("virtual://input", "from-factory.txt").WriteTo(ctx, &output); err != nil {
		t.Fatal(err)
	}
	readZIP(t, output.Bytes(), "from-factory.txt", "resolved")
}

func TestBuilderLocalContainmentAndZipSlip(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	cfg := DefaultConfig()
	cfg.AllowedRoots = []string{root}
	app := newTestApp(t, nil, nil)
	ctx := app.Context()
	outsideFile := filepath.Join(outside, "payload")
	if err := os.WriteFile(outsideFile, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBuilder(cfg, "").AddLocalFile(outsideFile).WriteTo(ctx, io.Discard); !errors.Is(err, zipstream.ErrPathNotAllowed) {
		t.Fatalf("outside read: %v", err)
	}
	if _, err := NewBuilder(cfg, "").SaveTo(ctx, filepath.Join(outside, "new")); !errors.Is(err, zipstream.ErrPathNotAllowed) {
		t.Fatalf("outside write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside write created a directory: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err == nil {
		if _, err := NewBuilder(cfg, "").Cache(filepath.Join(root, "escape", "child", "out.zip")).WriteTo(ctx, io.Discard); err == nil {
			t.Fatal("cache escaped allowed roots")
		}
		if _, err := os.Stat(filepath.Join(outside, "child")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("symlink write created a directory: %v", err)
		}
	}
	for name, b := range map[string]*Builder{
		"raw":       Create(ctx, "").AddRaw(nil, "../escape"),
		"local":     Create(ctx, "").AddLocalFile(outsideFile, "/C:/escape"),
		"disk":      Create(ctx, "").AddFromDisk("archives", "a.txt", `in\..\escape`),
		"directory": Create(ctx, "").AddDirectory("a/../escape"),
	} {
		t.Run(name, func(t *testing.T) {
			var output bytes.Buffer
			_, err := b.WriteTo(ctx, &output)
			if !errors.Is(err, zipstream.ErrInvalidFileName) || output.Len() != 0 {
				t.Fatalf("zip slip: bytes=%d error=%v", output.Len(), err)
			}
		})
	}
}

type testDNS struct{ addr netip.Addr }

func (d testDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{d.addr}, nil
}

func TestBuilderRemotePolicy(t *testing.T) {
	if err := NewBuilder(DefaultConfig(), "").Add("https://example.com/a.txt").Err(); !errors.Is(err, zipstream.ErrRemoteDisabled) {
		t.Fatalf("default remote access: %v", err)
	}
	cfg := DefaultConfig()
	cfg.RemotePolicy.AllowRemoteURLs = true
	if err := NewBuilder(cfg, "").AddURL("https://127.0.0.1/a.txt").Err(); !errors.Is(err, zipstream.ErrRemoteBlocked) {
		t.Fatalf("private IP: %v", err)
	}
	cfg.RemotePolicy.Resolver = testDNS{netip.MustParseAddr("10.0.0.4")}
	if _, err := NewBuilder(cfg, "").AddURL("https://example.com/a.txt").WriteTo(t.Context(), io.Discard); !errors.Is(err, zipstream.ErrRemoteBlocked) {
		t.Fatalf("private DNS result: %v", err)
	}

	var head, get atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "6")
		switch r.Method {
		case http.MethodHead:
			head.Add(1)
		case http.MethodGet:
			get.Add(1)
			_, _ = io.WriteString(w, "remote")
		}
	}))
	defer server.Close()
	cfg.RemotePolicy.AllowInsecureHTTP = true
	cfg.RemotePolicy.AllowedHosts = []string{"example.com"}
	cfg.RemotePolicy.Resolver = testDNS{netip.MustParseAddr("93.184.216.34")}
	cfg.RemotePolicy.BaseDialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "93.184.216.34:80" {
			return nil, errors.New("expected validated public IP")
		}
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	b := NewBuilder(cfg, "").AddURL("http://example.com/a.txt")
	predicted, err := b.PredictSize(t.Context())
	if err != nil || !b.CanPredictSize(t.Context()) || get.Load() != 0 {
		t.Fatalf("remote prediction %d, GET count %d: %v", predicted, get.Load(), err)
	}
	var output bytes.Buffer
	if n, err := b.WriteTo(t.Context(), &output); err != nil || n != predicted || head.Load() != 1 || get.Load() != 1 {
		t.Fatalf("remote streaming: %d, HEAD %d, GET %d: %v", n, head.Load(), get.Load(), err)
	}
	readZIP(t, output.Bytes(), "a.txt", "remote")
}

func TestPackageStartup(t *testing.T) {
	root := t.TempDir()
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{New(func(cfg *Config) {
		cfg.DeflateLevel = 8
	})}}, laraveltest.Env(map[string]string{
		"ZIPSTREAM_PREDICT_SIZE": "false", "ZIPSTREAM_COMPRESSION_METHOD": "deflate",
		"ZIPSTREAM_ALLOWED_ROOTS": root, "ZIPSTREAM_ENABLE_ZERO_HEADER": "false",
		"ZIPSTREAM_REMOTE_MAX_FILE_SIZE": "1234", "ZIPSTREAM_ALLOWED_REMOTE_HOSTS": "example.com, files.example.com",
	}))
	cfg := ConfigFrom(app.Context())
	if cfg.PredictSize || cfg.EnableZeroHeader || cfg.CompressionMethod != zipstream.Deflate ||
		cfg.DeflateLevel != 8 || cfg.RemotePolicy.MaxFileSize != 1234 ||
		len(cfg.RemotePolicy.AllowedHosts) != 2 || len(cfg.AllowedRoots) != 1 {
		t.Fatalf("config from application: %v", cfg)
	}
	cfg.AllowedRoots[0], cfg.RemotePolicy.AllowedHosts[0] = "changed", "changed"
	current := ConfigFrom(app.Context())
	if current.AllowedRoots[0] != root || current.RemotePolicy.AllowedHosts[0] != "example.com" {
		t.Fatal("ConfigFrom leaked mutable configuration")
	}
	for key, value := range map[string]string{
		"ZIPSTREAM_PREDICT_SIZE": "maybe", "ZIPSTREAM_ALLOW_REMOTE_FILES": "maybe",
		"ZIPSTREAM_ENABLE_ZIP64": "maybe", "ZIPSTREAM_COMPRESSION_METHOD": "brotli",
		"ZIPSTREAM_DEFLATE_LEVEL": "42", "ZIPSTREAM_REMOTE_MAX_FILE_SIZE": "-1",
		"ZIPSTREAM_CONFLICT_STRATEGY": "duplicate",
	} {
		t.Run(key, func(t *testing.T) {
			env := config.NewEnv(map[string]string{
				key: value, "APP_ENV": "testing", "APP_URL": "http://localhost",
				"SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync",
			})
			app, err := laravel.New(laravel.Options{Env: env, Packages: []laravel.Package{New()}})
			if err == nil {
				_ = app.Close()
				t.Fatal("application accepted invalid ZIP settings")
			}
			if !strings.Contains(err.Error(), "laravelzipstream") {
				t.Fatalf("startup failed for a different reason: %v", err)
			}
		})
	}
}

func TestBuilderS3UsesConfiguredDisk(t *testing.T) {
	b := NewBuilder(DefaultConfig(), "").Add("s3://bucket/object.txt")
	if !errors.Is(b.Err(), ErrUnsupportedSource) || !strings.Contains(b.Err().Error(), "AddFromDisk") {
		t.Fatalf("standalone S3 URI: %v", b.Err())
	}
}

func TestBuilderStreamsInProcess(t *testing.T) {
	var calls int
	app := newTestApp(t, func(r *routing.Router, _ *config.Config) {
		r.Get("/local-stream", func(r *web.Request) *web.Response {
			return Create(r.Context(), "local").AddCallback(func(context.Context) (io.ReadCloser, error) {
				calls++
				return io.NopCloser(strings.NewReader("in-process")), nil
			}, "payload.txt").Response()
		})
	}, nil)
	res := app.Get("/api/local-stream").AssertOK().AssertHeaderMissing("Content-Length")
	if calls != 1 {
		t.Fatalf("source callback ran %d times", calls)
	}
	readZIP(t, []byte(res.Body), "payload.txt", "in-process")
}

func TestBuilderMemoryBudgetsAndReservedOutputNames(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxRawBytes = 10
	b := NewBuilder(cfg, "bounded").AddRaw([]byte("123456"), "a.txt").AddRaw([]byte("78901"), "b.txt")
	if !errors.Is(b.Err(), zipstream.ErrLimitExceeded) {
		t.Fatalf("expected MaxRawBytes limit exceeded, got %v", b.Err())
	}

	metaCfg := DefaultConfig()
	metaCfg.MaxCentralDirectoryBytes = 1024
	b = NewBuilder(metaCfg, "meta")
	for i := range 30 {
		b.AddRaw([]byte("x"), "file-"+strconv.Itoa(i)+".txt", WithSourceComment(strings.Repeat("c", 50)))
	}
	if !errors.Is(b.Err(), zipstream.ErrLimitExceeded) {
		t.Fatalf("expected metadata budget limit exceeded, got %v", b.Err())
	}

	for _, name := range []string{"CON", "nul.zip", "COM1", "trailing."} {
		if _, err := NewBuilder(DefaultConfig(), name).AddRaw([]byte("x"), "ok.txt").SaveTo(context.Background(), t.TempDir()); !errors.Is(err, zipstream.ErrInvalidFileName) {
			t.Errorf("SaveTo(%q) = %v, want ErrInvalidFileName", name, err)
		}
	}
}
