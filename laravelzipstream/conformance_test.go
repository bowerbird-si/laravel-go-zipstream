package laravelzipstream

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
)

func loadCases[T any](t *testing.T, dir, file string) []T {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", dir, file+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Cases []T
	}
	if err := json.Unmarshal(data, &set); err != nil {
		t.Fatal(err)
	}
	return set.Cases
}

func TestConfigDefaultsFixtures(t *testing.T) {
	type fixture struct {
		ID, Key string
		Default any
	}
	const file = "config-defaults"
	want := loadCases[fixture](t, "conformance", file)
	inputs := loadCases[fixture](t, "cases", file)
	if len(want) != 8 || len(inputs) != len(want) {
		t.Fatalf("config cases: got %d fixtures and %d inputs", len(want), len(inputs))
	}
	cfg := ConfigFrom(laraveltest.New(t, laravel.Options{Packages: []laravel.Package{New()}}).Context())
	values := map[string]any{
		"predict_size":               cfg.PredictSize,
		"compression_method":         cfg.CompressionMethod.String(),
		"ascii_filenames":            cfg.ASCIIFilenames,
		"conflict_strategy":          cfg.ConflictStrategy.String(),
		"case_insensitive_conflicts": cfg.CaseInsensitiveConflicts,
	}
	for i, oracle := range want {
		t.Run(oracle.ID, func(t *testing.T) {
			if oracle.ID != inputs[i].ID || oracle.Key != inputs[i].Key {
				t.Fatalf("fixture and input differ: %+v, %+v", oracle, inputs[i])
			}
			switch oracle.Key {
			case "aws_anonymous_client":
				if oracle.Default != false || !errors.Is(NewBuilder(cfg, "").Add("s3://bucket/object").Err(), ErrUnsupportedSource) {
					t.Fatal("PHP AWS client default changed or Go accepted a standalone S3 URI")
				}
			case "handoff.enabled", "handoff.driver":
				defaults := map[string]any{"handoff.enabled": true, "handoff.driver": "local"}
				_, exposed := reflect.TypeFor[*Builder]().MethodByName("Handoff")
				if oracle.Default != defaults[oracle.Key] || exposed {
					t.Fatal("PHP handoff default changed or Go exposed a handoff API")
				}
			default:
				value, ok := values[oracle.Key]
				if !ok || value != oracle.Default {
					t.Fatalf("%s = %v, want %v", oracle.Key, value, oracle.Default)
				}
			}
		})
	}
}

type builderCase struct {
	ID, Kind, Scenario, Comment string
	Input                       string
	OutputName                  string `json:"output_name"`
	Directories                 []string
	Meta                        map[string]any
	Config                      map[string]any
	Items                       []struct {
		Kind, Data, Filename, Comment string
		ZipPath                       string `json:"zip_path"`
	}
}

type builderFixture struct {
	ID, Kind, Scenario, Exception, Fingerprint string
	OutputName                                 string   `json:"output_name"`
	CanPredict                                 bool     `json:"can_predict_zip_size"`
	ReportedSizeMatches                        bool     `json:"reported_size_matches_bytes"`
	FinalSizeMatches                           bool     `json:"final_size_matches_bytes"`
	ZipPaths                                   []string `json:"zip_paths"`
	ExactSize                                  *uint64  `json:"exact_size"`
	OrderIndependent                           bool     `json:"order_independent"`
	SavedEqualsCached                          bool     `json:"saved_equals_cached"`
	ThenSizeMatches                            bool     `json:"then_size_matches"`
	StreamingEvents                            int      `json:"streaming_event_count"`
	StreamedEvents                             int      `json:"streamed_event_count"`
	Archive                                    struct {
		EntryCount      int    `json:"entry_count"`
		Comment         string `json:"archive_comment"`
		TotalBytes      *int   `json:"total_bytes"`
		HasZIP64EOCD    bool   `json:"has_zip64_eocd"`
		HasZIP64Locator bool   `json:"has_zip64_locator"`
		Entries         []struct {
			Name, Comment string
			Directory     bool    `json:"is_directory"`
			Flags         uint16  `json:"flags"`
			Method        uint16  `json:"compression_method"`
			Version       uint16  `json:"version_needed"`
			Creator       uint16  `json:"version_made_by"`
			External      uint32  `json:"external_attributes"`
			CRC32         string  `json:"crc32"`
			Compressed    *uint64 `json:"compressed_size"`
			Uncompressed  uint64  `json:"uncompressed_size"`
			Extracted     uint64  `json:"extracted_size"`
			SHA256        string  `json:"extracted_sha256"`
		}
	}
}

func TestBuilderNameFixtures(t *testing.T)        { runBuilderFixtures(t, "name") }
func TestBuilderArchiveFixtures(t *testing.T)     { runBuilderFixtures(t, "build", "error") }
func TestBuilderPredictionFixtures(t *testing.T)  { runBuilderFixtures(t, "predict") }
func TestBuilderSaveAndCacheFixture(t *testing.T) { runBuilderFixtures(t, "save_and_cache") }
func TestBuilderFingerprintFixture(t *testing.T)  { runBuilderFixtures(t, "fingerprint") }

func runBuilderFixtures(t *testing.T, kinds ...string) {
	t.Helper()
	const file = "laravel-builder"
	want := loadCases[builderFixture](t, "conformance", file)
	inputs := loadCases[builderCase](t, "cases", file)
	if len(want) != 16 || len(inputs) != len(want) {
		t.Fatalf("builder cases: got %d fixtures and %d inputs", len(want), len(inputs))
	}
	seen := map[string]bool{}
	for i, c := range inputs {
		oracle := want[i]
		if seen[c.ID] || oracle.ID != c.ID || oracle.Kind != c.Kind || oracle.Scenario != c.Scenario {
			t.Fatalf("unexpected case %q", c.ID)
		}
		seen[c.ID] = true
		switch c.Kind {
		case "name", "build", "error", "predict", "save_and_cache", "fingerprint":
		default:
			t.Fatalf("unhandled case kind for %q", c.ID)
		}
		if slices.Contains(kinds, c.Kind) {
			t.Run(c.ID, func(t *testing.T) { checkBuilderFixture(t, c, oracle) })
		}
	}
}

func fixtureConfig(t *testing.T, c builderCase) Config {
	t.Helper()
	env := make(map[string]string, len(c.Config))
	for k, value := range c.Config {
		env["ZIPSTREAM_"+strings.ToUpper(k)] = fmt.Sprint(value)
	}
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{New()}}, laraveltest.Env(env))
	return ConfigFrom(app.Context())
}

func addFixtureItems(t *testing.T, b *Builder, c builderCase) {
	t.Helper()
	for _, d := range c.Directories {
		b.AddDirectory(d)
	}
	for _, item := range c.Items {
		switch item.Kind {
		case "raw":
			b.AddRaw([]byte(item.Data), item.ZipPath, WithSourceComment(item.Comment))
		case "local":
			file := filepath.Join(t.TempDir(), item.Filename)
			if err := os.WriteFile(file, []byte(item.Data), 0600); err != nil {
				t.Fatal(err)
			}
			src, err := NewLocalFile(file, item.ZipPath, nil, WithSourceComment(item.Comment))
			if err != nil {
				t.Fatal(err)
			}
			b.AddSource(src)
		default:
			t.Fatalf("unexpected source kind %q", item.Kind)
		}
	}
	if err := b.Err(); err != nil {
		t.Fatal(err)
	}
}

func checkBuilderFixture(t *testing.T, c builderCase, oracle builderFixture) {
	t.Helper()
	b := NewBuilder(fixtureConfig(t, c), c.OutputName).SetComment(c.Comment).SetMeta(c.Meta)
	switch c.Kind {
	case "name":
		if got := b.SetName(c.Input).OutputName(); got != oracle.OutputName {
			t.Fatalf("output name %q, want %q", got, oracle.OutputName)
		}
		return
	case "error":
		if c.Scenario != "raw_missing_filename" || oracle.Exception != `STS\ZipStream\Exceptions\FilenameMissingException` ||
			!errors.Is(b.AddRaw([]byte("bytes"), "").Err(), ErrFilenameMissing) {
			t.Fatalf("filename exception: PHP %s, Go %v", oracle.Exception, b.Err())
		}
		return
	case "save_and_cache":
		checkSaveAndCache(t, c, oracle)
		return
	}
	addFixtureItems(t, b, c)
	if c.Kind == "fingerprint" {
		got, err := b.Fingerprint(t.Context())
		if err != nil || got != oracle.Fingerprint {
			t.Fatalf("fingerprint %s, want %s: %v", got, oracle.Fingerprint, err)
		}
		slices.Reverse(c.Items)
		reversed := NewBuilder(DefaultConfig(), c.OutputName).SetComment(c.Comment).SetMeta(c.Meta)
		addFixtureItems(t, reversed, c)
		other, err := reversed.Fingerprint(t.Context())
		if err != nil || (got == other) != oracle.OrderIndependent {
			t.Fatalf("reversed fingerprint %s: %v", other, err)
		}
		return
	}

	if b.OutputName() != oracle.OutputName || b.Comment() != c.Comment ||
		!slices.Equal(b.Directories(), c.Directories) || b.CanPredictSize(t.Context()) != oracle.CanPredict {
		t.Fatalf("builder state: %s, comment %q, dirs %v, predictable %t", b.OutputName(), b.Comment(), b.Directories(), b.CanPredictSize(t.Context()))
	}
	var zipPaths []string
	for _, src := range b.Files() {
		zipPaths = append(zipPaths, src.ZipPath())
		if !b.Has("/" + src.ZipPath() + "/") {
			t.Fatalf("queued path %q missing", src.ZipPath())
		}
	}
	if !slices.Equal(zipPaths, oracle.ZipPaths) || b.Has("missing-file") {
		t.Fatalf("queued paths %v, want %v", zipPaths, oracle.ZipPaths)
	}
	var output bytes.Buffer
	size, err := b.WriteTo(t.Context(), &output)
	if err != nil || (size == uint64(output.Len())) != oracle.ReportedSizeMatches ||
		(b.FinalSize() == uint64(output.Len())) != oracle.FinalSizeMatches ||
		oracle.ExactSize != nil && size != *oracle.ExactSize {
		t.Fatalf("write: reported %d, final %d, actual %d: %v", size, b.FinalSize(), output.Len(), err)
	}
	if oracle.CanPredict {
		if n, err := b.PredictSize(t.Context()); err != nil || n != size {
			t.Fatalf("prediction=%d, actual=%d: %v", n, size, err)
		}
	} else if _, err := b.PredictSize(t.Context()); !errors.Is(err, zipstream.ErrSimulationFileUnknown) {
		t.Fatalf("prediction unexpectedly available: %v", err)
	}
	checkBuilderZIP(t, output.Bytes(), oracle)
}

func checkSaveAndCache(t *testing.T, c builderCase, oracle builderFixture) {
	t.Helper()
	root := t.TempDir()
	cachePath := filepath.Join(root, "cache", "archive.zip")
	outDir := filepath.Join(root, "out")
	var started, finished []any
	app := newTestApp(t, nil, nil,
		listen(t, &started, ZipStreaming{}), listen(t, &finished, ZipStreamed{}))
	var thenSize uint64
	b := Create(app.Context(), c.OutputName).Cache(cachePath).
		Then(func(_ context.Context, size uint64) { thenSize = size })
	addFixtureItems(t, b, c)
	size, err := b.SaveTo(app.Context(), outDir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(outDir, b.OutputName()))
	if err != nil {
		t.Fatal(err)
	}
	cached, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(saved, cached) != oracle.SavedEqualsCached ||
		(thenSize == size && thenSize == uint64(len(saved))) != oracle.ThenSizeMatches ||
		len(started) != oracle.StreamingEvents || len(finished) != oracle.StreamedEvents ||
		oracle.ExactSize == nil || size != *oracle.ExactSize {
		t.Fatalf("output %d, callback %d, event counts %d/%d", size, thenSize, len(started), len(finished))
	}
	checkBuilderZIP(t, saved, oracle)
}

func checkBuilderZIP(t *testing.T, data []byte, oracle builderFixture) {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	a := oracle.Archive
	eocd := len(data) - len(r.Comment) - 22
	hasLocator := eocd >= 20 && binary.LittleEndian.Uint32(data[eocd-20:]) == 0x07064b50
	hasZip64 := eocd >= 76 && hasLocator && binary.LittleEndian.Uint32(data[eocd-76:]) == 0x06064b50
	if len(r.File) != a.EntryCount || len(r.File) != len(a.Entries) || r.Comment != a.Comment ||
		hasLocator != a.HasZIP64Locator || hasZip64 != a.HasZIP64EOCD ||
		a.TotalBytes != nil && len(data) != *a.TotalBytes {
		t.Fatalf("archive size=%d comment=%q entry count=%d ZIP64=%t locator=%t", len(data), r.Comment, len(r.File), hasZip64, hasLocator)
	}
	for i, f := range r.File {
		e := a.Entries[i]
		if f.Name != e.Name || f.Comment != e.Comment || f.Flags != e.Flags ||
			f.Method != e.Method || f.ReaderVersion != e.Version || f.CreatorVersion != e.Creator ||
			f.ExternalAttrs != e.External || fmt.Sprintf("%08x", f.CRC32) != e.CRC32 ||
			f.UncompressedSize64 != e.Uncompressed || f.FileInfo().IsDir() != e.Directory ||
			e.Compressed != nil && f.CompressedSize64 != *e.Compressed {
			t.Fatalf("entry %d header %+v, want %+v", i, f.FileHeader, e)
		}
		reader, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.New()
		n, readErr := io.Copy(hash, reader)
		if err := errors.Join(readErr, reader.Close()); err != nil || uint64(n) != e.Extracted || fmt.Sprintf("%x", hash.Sum(nil)) != e.SHA256 {
			t.Fatalf("entry %d extraction: size %d hash %x: %v", i, n, hash.Sum(nil), err)
		}
	}
}
