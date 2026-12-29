package zipstream

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	c := DefaultConfig()
	if c.OperationMode != ModeNormal || c.DefaultCompressionMethod != Deflate || c.DefaultDeflateLevel != 6 ||
		!c.EnableZip64 || !c.DefaultEnableZeroHeader || c.SendHTTPHeaders || c.FlushOutput ||
		c.ChunkSize != 64<<10 || c.MaxEntries != 100_000 || c.MaxCentralDirectoryBytes != 32<<20 ||
		c.MaxArchiveBytes != 0 || c.Clock == nil || c.ContentDisposition != "attachment" || c.ContentType != "application/x-zip" {
		t.Fatalf("unexpected defaults: %v", c)
	}
	for _, opt := range []Option{
		WithOperationMode(10), WithComment(strings.Repeat("x", max16+1)), WithDefaultCompressionMethod(1),
		WithDefaultDeflateLevel(-2), WithDefaultDeflateLevel(10), WithChunkSize(4095), WithChunkSize(1<<20 + 1),
		WithMaxEntries(0), WithMaxCentralDirectoryBytes(1023), WithClock(nil), WithContentType("a\rb"),
		WithContentDisposition("a\x00b"),
	} {
		c := DefaultConfig()
		opt(&c)
		if err := c.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("invalid config accepted: %v", c)
		}
	}
	c.Comment, c.OutputName, c.ContentType, c.ContentDisposition = "private-note", "private-name", "private-type", "private-disposition"
	for _, value := range []string{fmt.Sprint(c), fmt.Sprintf("%#v", c), c.LogValue().String()} {
		if strings.Contains(value, "private-") {
			t.Fatal("configuration log includes sensitive values")
		}
	}
	for _, m := range []CompressionMethod{Store, Deflate} {
		got, err := ParseCompressionMethod(m.String())
		if err != nil || got != m {
			t.Fatalf("compression method %v %v", got, err)
		}
	}
	if _, err := ParseCompressionMethod("unknown"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
	for _, strategy := range []ConflictStrategy{ConflictSkip, ConflictReplace, ConflictRename} {
		got, err := ParseConflictStrategy(strategy.String())
		if err != nil || got != strategy {
			t.Fatalf("conflict strategy %v %v", got, err)
		}
	}
	if _, err := ParseConflictStrategy("unknown"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
}

func TestFilenameRules(t *testing.T) {
	for _, path := range []string{"", "/", "../x", "/./x", `x\..\z`, `x/.\z`, `C:\docs`, "/c:docs", "file\x00", "file\x1f", "file\x7f", strings.Repeat("x", max16+1)} {
		if _, err := FilterFilename(path); !errors.Is(err, ErrInvalidFileName) {
			t.Errorf("FilterFilename(%q) error = %v", path, err)
		}
		if _, err := NormalizeZipPath(path, true); !errors.Is(err, ErrInvalidFileName) {
			t.Errorf("NormalizeZipPath(%q) error = %v", path, err)
		}
	}
	for _, path := range []string{"中文/report.txt", "a/../report", "a/․/report", "a/‥/report", "😀/", `a\中文\z`, "Ƈ:root"} {
		if _, err := NormalizeZipPath(path, true); !errors.Is(err, ErrInvalidFileName) {
			t.Errorf("NormalizeZipPath(%q) error = %v", path, err)
		}
	}
	cases := map[string]string{
		"/docs//Crème brûlée.txt":     "docs/Creme brulee.txt",
		"中文_にほんご_Ч_Ɯ_☺_someascii.txt": "__C___someascii.txt",
		"///Résumé///":                "Resume/",
	}
	for in, want := range cases {
		if got, err := NormalizeZipPath(in, true); err != nil || got != want {
			t.Errorf("NormalizeZipPath(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{
		"a.", "a ", "dir./file.txt", "dir /file.txt",
		"CON", "prn.txt", "Aux.tar.gz", "sub/nul", "COM1", "com9.log", "LPT1.bin", "lpt9",
		"CONIN$", "conout$.txt", "COM\u00b9", "com\u00b2.txt", "COM\u00b3.log",
		"LPT\u00b9", "lpt\u00b2.bin", "LPT\u00b3", "CON .txt", "nul  .zip", "dir/aux .log",
	} {
		if _, err := FilterFilename(bad); !errors.Is(err, ErrInvalidFileName) {
			t.Errorf("FilterFilename(%q) = %v, want ErrInvalidFileName", bad, err)
		}
		if _, err := NormalizeZipPath(bad, true); !errors.Is(err, ErrInvalidFileName) {
			t.Errorf("NormalizeZipPath(%q) = %v, want ErrInvalidFileName", bad, err)
		}
	}
	if got, err := FilterFilename(`/a\b:c*?"<>|`); err != nil || got != "a_b_c______" {
		t.Fatalf("filtered path %q, %v", got, err)
	}
	if got, err := NormalizeZipPath("/café//中", false); err != nil || got != "café/中" {
		t.Fatalf("unicode path %q, %v", got, err)
	}
	full := strings.Repeat("x", max16)
	if got, err := FilterFilename(full); err != nil || got != full {
		t.Fatalf("65535-byte name rejected: %v", err)
	}
	for path, want := range map[string]string{"": "download.zip", "backup": "backup.zip", "backup.zip": "backup.zip", "backup.zip.zip": "backup.zip", "backup.ZIP": "backup.ZIP.zip"} {
		if got := EnsureZipExtension(path); got != want {
			t.Errorf("EnsureZipExtension(%q) = %q", path, got)
		}
	}
}

func TestHTTPHeaders(t *testing.T) {
	h, err := HTTPHeaders(" \"a';中 #[]~.zip ", "attachment", "application/zip")
	want := "attachment; filename*=UTF-8''a%E4%B8%AD%20%23%5B%5D~.zip"
	if err != nil || h.Get("Content-Disposition") != want || h.Get("Pragma") != "" ||
		h.Get("Cache-Control") != "private, no-store" || h.Get("Content-Transfer-Encoding") != "binary" {
		t.Fatalf("headers %v, %v", h, err)
	}
	for _, name := range []string{"a/b", "a\\b", "a\nb", "a\x00", "a\x7f", "\xff", "..", "  ", strings.Repeat("a", 1025), strings.Repeat("中", 114)} {
		if _, err := HTTPHeaders(name, "inline", "application/zip"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("download name %q: %v", name, err)
		}
	}
	if _, err := HTTPHeaders(strings.Repeat("a", 1024), "inline", "application/zip"); err != nil {
		t.Fatal(err)
	}
	h, err = HTTPHeaders("", "inline", "application/zip")
	if err != nil || h.Get("Content-Disposition") != "inline" {
		t.Fatalf("empty output name: %v %v", h, err)
	}
	for _, input := range []string{"\r", "\n", "\x00"} {
		if _, err := HTTPHeaders("", input, "application/zip"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatal(err)
		}
		if _, err := HTTPHeaders("", "attachment", input); !errors.Is(err, ErrInvalidConfig) {
			t.Fatal(err)
		}
	}
}

func TestDateTimeToDOSTime(t *testing.T) {
	earliest := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	latest := time.Date(2107, 12, 31, 23, 59, 59, 0, time.UTC)
	for _, test := range []struct {
		stamp time.Time
		want  uint32
	}{
		{earliest, 0x00210000}, {earliest.Add(time.Second), 0x00210000},
		{earliest.Add(2 * time.Second), 0x00210001}, {latest, 0xff9fbf7d},
		{earliest.In(time.FixedZone("east", 3600)), 0x00210800},
	} {
		got, err := DateTimeToDOSTime(test.stamp)
		if err != nil || got != test.want {
			t.Errorf("DateTimeToDOSTime(%s) = %x, %v, want %x", test.stamp, got, err, test.want)
		}
	}
	for _, stamp := range []time.Time{earliest.Add(-time.Nanosecond), latest.Add(time.Second), earliest.In(time.FixedZone("west", -3600))} {
		if _, err := DateTimeToDOSTime(stamp); !errors.Is(err, ErrDOSTimeOverflow) {
			t.Errorf("accepted out-of-range time %s: %v", stamp, err)
		}
	}
}

func TestQueueConflicts(t *testing.T) {
	for _, test := range []struct {
		strategy   ConflictStrategy
		want       string
		accepted   bool
		count      int
		firstValue int
	}{
		{ConflictSkip, "docs/Report.pdf", false, 1, 1},
		{ConflictReplace, "docs/report.pdf", true, 1, 2},
		{ConflictRename, "docs/report_1.pdf", true, 2, 1},
	} {
		q := NewConflictQueue[int](test.strategy)
		if _, ok, err := q.Add("docs/Report.pdf", 1); err != nil || !ok {
			t.Fatalf("add: %t %v", ok, err)
		}
		name, ok, err := q.Add("docs/report.pdf", 2)
		if err != nil || name != test.want || ok != test.accepted || len(q.Entries()) != test.count || q.Entries()[0].Value != test.firstValue {
			t.Fatalf("%s: %q, %t, %v, entries %v", test.strategy, name, ok, err, q.Entries())
		}
	}
	q := NewConflictQueue[int](ConflictRename)
	for _, name := range []string{"docs/report_1.pdf", "docs/report_2.pdf", "README"} {
		if _, _, err := q.Add(name, 0); err != nil {
			t.Fatal(err)
		}
	}
	for in, want := range map[string]string{
		"docs/report.pdf": "docs/report_3.pdf", "README": "README_1", ".hidden": "_1.hidden",
		"dir/": "dir_1/", "data.tar.gz": "data.tar_1.gz",
	} {
		if got := q.UniqueZipPath(in); got != want {
			t.Errorf("UniqueZipPath(%q) = %q", in, got)
		}
	}
	q = NewConflictQueue[int](ConflictSkip)
	q.CaseInsensitive = false
	for _, name := range []string{"REPORT", "report"} {
		if _, ok, err := q.Add(name, 0); !ok || err != nil {
			t.Fatalf("case-sensitive add: %t %v", ok, err)
		}
	}
}
