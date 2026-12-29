package zipstream

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type coreCase struct {
	ID, Kind, Mode, Scenario, Name, Data string
	Timestamp                            time.Time
	OutputName                           string `json:"output_name"`
	ContentDisposition                   string `json:"content_disposition"`
	ContentType                          string `json:"content_type"`
	ExactSize                            int64  `json:"exact_size"`
	Options                              struct {
		Comment     string
		Compression string `json:"default_compression_method"`
		Level       int    `json:"default_deflate_level"`
		Zip64       bool   `json:"enable_zip64"`
		ZeroHeader  bool   `json:"default_enable_zero_header"`
	}
	Entries []struct {
		Type, Name, Data, Comment string
		Timestamp                 time.Time
		Compression               string `json:"compression_method"`
		Level                     *int   `json:"deflate_level"`
		MaxSize                   *int64 `json:"max_size"`
		ExactSize                 *int64 `json:"exact_size"`
		ZeroHeader                *bool  `json:"enable_zero_header"`
	}
}

type coreFixture struct {
	ID, Kind, Mode, Scenario, Exception string
	Archive                             map[string]any
	Headers                             []string
	DuringSimulation                    int     `json:"bytes_written_during_simulate"`
	PredictedMatches                    bool    `json:"predicted_matches_actual"`
	PredictedSize                       *uint64 `json:"predicted_size"`
}

var coreFixtureGroups = map[string][]string{
	"archive": {
		"core-empty-archive", "core-single-store-zero-header", "core-single-store-no-zero-header",
		"core-single-store-no-zip64", "core-single-deflate-default", "core-single-deflate-no-zero-header",
		"core-deflate-levels", "core-multiple-files-and-directories", "core-utf8-filename-and-comment",
		"core-empty-file-entries", "core-dos-time-minimum", "core-dos-time-odd-second",
		"core-max-size-truncation", "core-exact-size-match", "core-filename-filter-leading-slashes",
	},
	"sources":    {"core-add-file-from-path", "core-add-file-from-stream"},
	"simulation": {"core-simulate-strict-store", "core-simulate-lax-deflate"},
	"headers":    {"core-http-headers-default", "core-http-headers-special-chars"},
	"errors": {
		"core-dos-time-overflow", "core-exact-size-mismatch", "core-simulate-strict-unknown-fails",
		"core-add-file-from-path-missing", "core-finish-twice-fails",
	},
}

func TestCoreArchiveFixtures(t *testing.T)    { runCoreFixtures(t, "archive") }
func TestCoreSourceFixtures(t *testing.T)     { runCoreFixtures(t, "sources") }
func TestCoreSimulationFixtures(t *testing.T) { runCoreFixtures(t, "simulation") }
func TestCoreHeaderFixtures(t *testing.T)     { runCoreFixtures(t, "headers") }
func TestCoreErrorFixtures(t *testing.T)      { runCoreFixtures(t, "errors") }

func TestCoreEntryNamesRejectTraversal(t *testing.T) {
	for _, path := range []string{"../outside", "dir/../outside", `dir\..\outside`, "/C:/outside", "nul\x00.txt"} {
		var output bytes.Buffer
		stream, err := New(&output)
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.AddFile(path, nil); !errors.Is(err, ErrInvalidFileName) || output.Len() != 0 {
			t.Fatalf("%q: bytes=%d, error=%v", path, output.Len(), err)
		}
	}
}

func readCoreJSON(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func runCoreFixtures(t *testing.T, group string) {
	t.Helper()
	const filename = "zipstream-core.json"
	var oracle struct{ Cases []coreFixture }
	readCoreJSON(t, "testdata/conformance/"+filename, &oracle)
	var inputs struct{ Cases []coreCase }
	readCoreJSON(t, "testdata/cases/"+filename, &inputs)
	var manifest struct {
		FormatVersion int `json:"format_version"`
		TotalCases    int `json:"total_cases"`
		Files         map[string]int
		Packages      map[string]string
	}
	readCoreJSON(t, "testdata/conformance/manifest.json", &manifest)
	if manifest.FormatVersion != 1 || manifest.TotalCases != 50 ||
		manifest.Files[filename] != len(oracle.Cases) || len(inputs.Cases) != len(oracle.Cases) ||
		manifest.Packages["maennchen/zipstream-php"] != "3.2.2" ||
		manifest.Packages["stechstudio/laravel-zipstream"] != "5.15.0" {
		t.Fatalf("unexpected fixture provenance or count: %+v", manifest)
	}
	seen := map[string]bool{}
	for _, groupIDs := range coreFixtureGroups {
		for _, id := range groupIDs {
			if seen[id] {
				t.Fatalf("fixture %s occurs in multiple groups", id)
			}
			seen[id] = true
		}
	}
	fixtures := map[string]coreFixture{}
	for _, c := range oracle.Cases {
		if !seen[c.ID] || fixtures[c.ID].ID != "" {
			t.Fatalf("unexpected fixture %s", c.ID)
		}
		fixtures[c.ID] = c
	}
	cases := map[string]coreCase{}
	for _, c := range inputs.Cases {
		want, ok := fixtures[c.ID]
		if !ok || cases[c.ID].ID != "" || want.Kind != c.Kind || want.Scenario != c.Scenario || want.Mode != c.Mode {
			t.Fatalf("unexpected case input %s", c.ID)
		}
		cases[c.ID] = c
	}
	for _, id := range coreFixtureGroups[group] {
		t.Run(id, func(t *testing.T) {
			runCoreCase(t, cases[id], fixtures[id])
		})
	}
}

func runCoreCase(t *testing.T, c coreCase, want coreFixture) {
	t.Helper()
	switch c.Kind {
	case "error":
		checkCoreError(t, c, want)
		return
	case "http_headers":
		checkCoreHeaders(t, c, want)
		return
	case "archive", "simulate", "from_path", "from_stream":
	default:
		t.Fatalf("unhandled case kind %q", c.Kind)
	}
	var output bytes.Buffer
	mode := ModeNormal
	switch c.Mode {
	case "strict":
		mode = ModeSimulateStrict
	case "lax":
		mode = ModeSimulateLax
	}
	stream := addCoreEntries(t, &output, c, mode)
	size, err := stream.Finish()
	if err != nil {
		t.Fatal(err)
	}
	if mode != ModeNormal {
		if output.Len() != want.DuringSimulation || want.PredictedSize != nil && size != *want.PredictedSize {
			t.Fatalf("simulated %d bytes, emitted %d", size, output.Len())
		}
		actual, err := stream.ExecuteSimulation()
		if err != nil || (actual == size) != want.PredictedMatches || actual != uint64(output.Len()) {
			t.Fatalf("replayed size=%d, prediction=%d, output=%d: %v", actual, size, output.Len(), err)
		}
	} else if size != uint64(output.Len()) {
		t.Fatalf("reported size=%d, output=%d", size, output.Len())
	}

	archive, deflated := inspectCoreZIP(t, output.Bytes())
	compareFixture(t, "archive", archive, want.Archive)
	if deflated && mode == ModeNormal {
		simulated := addCoreEntries(t, io.Discard, c, ModeSimulateLax)
		n, err := simulated.Finish()
		if err != nil || n != size {
			t.Fatalf("lax prediction=%d, actual=%d: %v", n, size, err)
		}
	}
}

func addCoreEntries(t *testing.T, output io.Writer, c coreCase, mode OperationMode) *Stream {
	t.Helper()
	cfg := DefaultConfig()
	cfg.OperationMode = mode
	if c.Options.Compression != "" {
		method, err := ParseCompressionMethod(c.Options.Compression)
		if err != nil {
			t.Fatal(err)
		}
		cfg.DefaultCompressionMethod = method
		cfg.DefaultDeflateLevel = c.Options.Level
		cfg.Comment = c.Options.Comment
		cfg.EnableZip64 = c.Options.Zip64
		cfg.DefaultEnableZeroHeader = c.Options.ZeroHeader
	} else {
		cfg.DefaultCompressionMethod = Store
	}
	stream, err := New(output, WithConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	switch c.Kind {
	case "from_path":
		path := filepath.Join(t.TempDir(), "payload")
		if err := os.WriteFile(path, []byte(c.Data), 0600); err != nil {
			t.Fatal(err)
		}
		err = stream.AddFileFromPath(c.Name, path, LastModified(c.Timestamp))
	case "from_stream":
		err = stream.AddFileFromReader(c.Name, strings.NewReader(c.Data), LastModified(c.Timestamp))
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Entries {
		opts := []FileOption{LastModified(e.Timestamp), FileComment(e.Comment)}
		if e.Compression != "" {
			m, err := ParseCompressionMethod(e.Compression)
			if err != nil {
				t.Fatal(err)
			}
			opts = append(opts, FileCompressionMethod(m))
		}
		if e.Level != nil {
			opts = append(opts, FileDeflateLevel(*e.Level))
		}
		if e.ZeroHeader != nil {
			opts = append(opts, ZeroHeader(*e.ZeroHeader))
		}
		if e.MaxSize != nil {
			opts = append(opts, MaxSize(*e.MaxSize))
		}
		if e.ExactSize != nil {
			opts = append(opts, ExactSize(*e.ExactSize))
		}
		switch e.Type {
		case "file":
			err = stream.AddFile(e.Name, []byte(e.Data), opts...)
		case "directory":
			err = stream.AddDirectory(e.Name, opts...)
		default:
			t.Fatalf("unexpected input type %q", e.Type)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return stream
}

func checkCoreHeaders(t *testing.T, c coreCase, want coreFixture) {
	t.Helper()
	var got []string
	stream, err := New(io.Discard, WithOutputName(c.OutputName), WithContentType(c.ContentType),
		WithContentDisposition(c.ContentDisposition), WithSendHTTPHeaders(true),
		WithHTTPHeaderCallback(func(name, value string) { got = append(got, name+": "+value) }))
	if c.ID == "core-http-headers-special-chars" {
		// PHP strips the line break. Go requires a single download name without controls.
		if !errors.Is(err, ErrInvalidConfig) || len(got) != 0 {
			t.Fatalf("download name: %v, headers %v", err, got)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Finish(); err != nil {
		t.Fatal(err)
	}
	// Go deliberately hardens caching headers to "Cache-Control: private, no-store"
	// (omitting "Pragma: public") while matching Content-Type, RFC 5987 Content-Disposition,
	// and Content-Transfer-Encoding from the PHP fixture.
	expected := make([]string, 0, len(want.Headers))
	for _, line := range want.Headers {
		switch {
		case strings.HasPrefix(line, "Pragma: "):
			continue
		case strings.HasPrefix(line, "Cache-Control: "):
			expected = append(expected, "Cache-Control: private, no-store")
		default:
			expected = append(expected, line)
		}
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("headers:\n got %q\nwant %q", got, expected)
	}
}

func checkCoreError(t *testing.T, c coreCase, oracle coreFixture) {
	t.Helper()
	stream, err := New(io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var sentinel error
	var exception string
	switch c.Scenario {
	case "dos_time_overflow":
		err = stream.AddFile("x", nil, LastModified(c.Timestamp))
		sentinel, exception = ErrDOSTimeOverflow, `ZipStream\Exception\DosTimeOverflowException`
	case "exact_size_mismatch":
		err = stream.AddFile("x", []byte(c.Data), ExactSize(c.ExactSize))
		sentinel, exception = ErrFileSizeIncorrect, `ZipStream\Exception\FileSizeIncorrectException`
	case "simulate_strict_unknown":
		strict, newErr := New(io.Discard, WithOperationMode(ModeSimulateStrict))
		if newErr != nil {
			t.Fatal(newErr)
		}
		err = strict.AddFileFromReader("x", strings.NewReader("unknown"))
		sentinel, exception = ErrSimulationFileUnknown, `ZipStream\Exception\SimulationFileUnknownException`
	case "file_not_found":
		err = stream.AddFileFromPath("x", filepath.Join(t.TempDir(), "missing"))
		sentinel, exception = ErrFileNotFound, `ZipStream\Exception\FileNotFoundException`
	case "finish_twice":
		if _, err := stream.Finish(); err != nil {
			t.Fatal(err)
		}
		_, err = stream.Finish()
		sentinel, exception = ErrArchiveFinished, "RuntimeException"
	default:
		t.Fatalf("unhandled exception scenario %q", c.Scenario)
	}
	if oracle.Exception != exception || !errors.Is(err, sentinel) {
		t.Fatalf("PHP %s, expected %s mapped to %v, got %v", oracle.Exception, exception, sentinel, err)
	}
}

type zipInspection struct {
	t    *testing.T
	data []byte
}

func (z zipInspection) at(offset, size uint64) []byte {
	z.t.Helper()
	if offset > uint64(len(z.data)) || size > uint64(len(z.data))-offset {
		z.t.Fatalf("truncated ZIP field at %d with length %d", offset, size)
	}
	return z.data[offset : offset+size]
}

var u16 = binary.LittleEndian.Uint16
var u32 = binary.LittleEndian.Uint32
var u64 = binary.LittleEndian.Uint64

func (z zipInspection) record(offset, length uint64, signature uint32) []byte {
	z.t.Helper()
	header := z.at(offset, length)
	if got := u32(header); got != signature {
		z.t.Fatalf("ZIP signature at %d: got %#08x, want %#08x", offset, got, signature)
	}
	return header
}

type zipExtras struct {
	tags  []any
	zip64 []byte
}

func extraFields(t *testing.T, fields []byte) zipExtras {
	t.Helper()
	result := zipExtras{tags: []any{}}
	for len(fields) != 0 {
		if len(fields) < 4 {
			t.Fatal("truncated ZIP extra header")
		}
		tag, size := u16(fields), int(u16(fields[2:]))
		if size > len(fields)-4 {
			t.Fatalf("truncated ZIP extra field %#x", tag)
		}
		result.tags = append(result.tags, float64(tag))
		switch tag {
		case 1:
			if result.zip64 != nil || size == 0 || size%8 != 0 {
				t.Fatal("invalid ZIP64 extra field")
			}
			result.zip64 = fields[4 : 4+size]
		case 0x5653:
			if size != 0 {
				t.Fatal("Zs marker must have an empty payload")
			}
		}
		fields = fields[4+size:]
	}
	return result
}

func (e *zipExtras) wide(t *testing.T, narrow uint32) uint64 {
	t.Helper()
	if narrow != max32 {
		return uint64(narrow)
	}
	if len(e.zip64) < 8 {
		t.Fatal("ZIP64 extra field is missing a required value")
	}
	value := u64(e.zip64)
	e.zip64 = e.zip64[8:]
	return value
}

func inspectCoreZIP(t *testing.T, data []byte) (map[string]any, bool) {
	t.Helper()
	std, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	z := zipInspection{t, data}
	if len(data) < 22+len(std.Comment) {
		t.Fatal("missing ZIP end record")
	}
	end := uint64(len(data) - 22 - len(std.Comment))
	eocd := z.record(end, 22, 0x06054b50)
	count, cdSize, cd := uint64(u16(eocd[10:])), uint64(u32(eocd[12:])), uint64(u32(eocd[16:]))
	if u16(eocd[4:]) != 0 || u16(eocd[6:]) != 0 || u16(eocd[8:]) != u16(eocd[10:]) ||
		int(u16(eocd[20:])) != len(std.Comment) {
		t.Fatal("invalid ZIP end record")
	}

	hasLocator := end >= 20 && u32(z.at(end-20, 4)) == 0x07064b50
	hasZip64 := false
	if hasLocator {
		locator := z.record(end-20, 20, 0x07064b50)
		zipEnd := u64(locator[8:])
		record := z.record(zipEnd, 56, 0x06064b50)
		hasZip64 = true
		if u64(record[4:]) != 44 || u32(locator[4:]) != 0 || u32(locator[16:]) != 1 ||
			zipEnd+56 != end-20 || u32(record[16:]) != 0 || u32(record[20:]) != 0 ||
			u64(record[24:]) != u64(record[32:]) {
			t.Fatal("invalid ZIP64 end records")
		}
		count, cdSize, cd = u64(record[32:]), u64(record[40:]), u64(record[48:])
		end = zipEnd
	}
	if count != uint64(len(std.File)) || cd > end || cdSize != end-cd {
		t.Fatal("inconsistent central directory bounds")
	}

	entries := make([]any, 0, len(std.File))
	var localEnd uint64
	deflated := false
	for _, file := range std.File {
		h := z.record(cd, 46, 0x02014b50)
		nameLen, extraLen, commentLen := uint64(u16(h[28:])), uint64(u16(h[30:])), uint64(u16(h[32:]))
		name := string(z.at(cd+46, nameLen))
		extras := extraFields(t, z.at(cd+46+nameLen, extraLen))
		comment := string(z.at(cd+46+nameLen+extraLen, commentLen))
		cd += 46 + nameLen + extraLen + commentLen
		us := extras.wide(t, u32(h[24:]))
		cs := extras.wide(t, u32(h[20:]))
		offset := extras.wide(t, u32(h[42:]))
		if offset != localEnd || len(extras.zip64) != 0 || file.Name != name ||
			file.UncompressedSize64 != us || file.CompressedSize64 != cs {
			t.Fatalf("inconsistent central directory for %q", name)
		}
		entry, next := z.inspectEntry(file, h, extras.tags, name, comment, offset)
		localEnd = next
		entries = append(entries, entry)
		deflated = deflated || file.Method == zip.Deflate
	}
	if cd != end || localEnd != end-cdSize {
		t.Fatal("ZIP records have gaps or overlap")
	}
	return map[string]any{
		"entries": entries, "entry_count": float64(count), "archive_comment": std.Comment,
		"total_bytes": float64(len(data)), "has_zip64_eocd": hasZip64, "has_zip64_locator": hasLocator,
	}, deflated
}

func (z zipInspection) inspectEntry(file *zip.File, h []byte, tags []any, name, comment string, offset uint64) (map[string]any, uint64) {
	z.t.Helper()
	l := z.record(offset, 30, 0x04034b50)
	nameLen, extraLen := uint64(u16(l[26:])), uint64(u16(l[28:]))
	lfhName := string(z.at(offset+30, nameLen))
	extras := extraFields(z.t, z.at(offset+30+nameLen, extraLen))
	flags, version, method := u16(h[8:]), u16(h[6:]), u16(h[10:])
	if name != lfhName || u16(l[4:]) != version || u16(l[6:]) != flags ||
		u16(l[8:]) != method || u32(l[10:]) != u32(h[12:]) {
		z.t.Fatalf("inconsistent local header for %q", name)
	}
	descriptor := flags&0x0008 != 0
	// ZIP64 extras order the uncompressed length first, then the compressed length.
	wideUncompressed := extras.wide(z.t, u32(l[22:]))
	wideCompressed := extras.wide(z.t, u32(l[18:]))
	if len(extras.zip64) != 0 {
		z.t.Fatalf("unexpected ZIP64 local values for %q", name)
	}
	dataOffset := offset + 30 + nameLen + extraLen
	stdOffset, err := file.DataOffset()
	if err != nil || stdOffset != int64(dataOffset) {
		z.t.Fatalf("entry data offset %d, archive/zip offset %d: %v", dataOffset, stdOffset, err)
	}
	cs, us, crc := file.CompressedSize64, file.UncompressedSize64, u32(h[16:])
	z.at(dataOffset, cs)
	next := dataOffset + cs
	var desc any
	if descriptor {
		if u32(l[14:]) != 0 || wideCompressed != 0 || wideUncompressed != 0 {
			z.t.Fatalf("zero header contains payload stats for %q", name)
		}
		width := uint64(16)
		wide := version == 45
		if wide {
			width = 24
		}
		d := z.record(next, width, 0x08074b50)
		dc, du := uint64(u32(d[8:])), uint64(u32(d[12:]))
		if wide {
			dc, du = u64(d[8:]), u64(d[16:])
		}
		if dc != cs || du != us || u32(d[4:]) != crc {
			z.t.Fatalf("descriptor differs from central directory for %q", name)
		}
		desc = map[string]any{"zip64": wide, "crc32": fmt.Sprintf("%08x", u32(d[4:])), "compressed_size": float64(dc), "uncompressed_size": float64(du)}
		next += width
	} else if u32(l[14:]) != crc || wideCompressed != cs || wideUncompressed != us {
		z.t.Fatalf("precalculated header differs from central directory for %q", name)
	}

	r, err := file.Open()
	if err != nil {
		z.t.Fatal(err)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, r)
	if err := errors.Join(err, r.Close()); err != nil {
		z.t.Fatal(err)
	}
	return map[string]any{
		"name": name, "lfh_name": lfhName, "comment": comment, "is_directory": file.FileInfo().IsDir(),
		"version_made_by": float64(u16(h[4:])), "version_needed": float64(version),
		"lfh_version_needed": float64(u16(l[4:])), "flags": float64(flags),
		"has_zero_header": descriptor, "has_efs": flags&0x0800 != 0, "compression_method": float64(method),
		"crc32": fmt.Sprintf("%08x", crc), "uncompressed_size": float64(us), "compressed_size": float64(cs),
		"lfh_crc32": fmt.Sprintf("%08x", u32(l[14:])), "lfh_compressed_size": float64(u32(l[18:])),
		"lfh_uncompressed_size": float64(u32(l[22:])), "external_attributes": float64(u32(h[38:])),
		"lfh_extra_tags": extras.tags, "cd_extra_tags": tags, "data_descriptor": desc,
		"extracted_size": float64(n), "extracted_sha256": fmt.Sprintf("%x", hash.Sum(nil)),
		"dos_time": float64(u16(h[12:])), "dos_date": float64(u16(h[14:])),
	}, next
}

func compareFixture(t *testing.T, field string, got, want any) {
	t.Helper()
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			t.Fatalf("%s: got %v, want %v", field, got, want)
		}
		deflated := w["compression_method"] == float64(zip.Deflate)
		for key, value := range w {
			actual, exists := g[key]
			if !exists {
				t.Fatalf("%s.%s: field missing", field, key)
			}
			// PHP uses zlib. Validate the actual Go compressed lengths against
			// the emitted headers and descriptor in inspectEntry.
			if deflated {
				switch key {
				case "compressed_size":
					continue
				case "lfh_compressed_size":
					if w["has_zero_header"] == false {
						continue
					}
				case "data_descriptor":
					if descriptor, ok := value.(map[string]any); ok {
						copy := map[string]any{}
						for name, v := range descriptor {
							if name != "compressed_size" {
								copy[name] = v
							}
						}
						value = copy
					}
				}
			}
			compareFixture(t, field+"."+key, actual, value)
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			t.Fatalf("%s: got %v, want %v", field, got, want)
		}
		for i := range w {
			compareFixture(t, fmt.Sprintf("%s[%d]", field, i), g[i], w[i])
		}
	default:
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v, want %v", field, got, want)
		}
	}
}

func TestCoreZIP64ArchiveEndRecords(t *testing.T) {
	var out bytes.Buffer
	s, err := New(&out)
	if err != nil {
		t.Fatal(err)
	}
	for i := range max16 {
		if err := s.AddDirectory(fmt.Sprintf("dir/%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	size, err := s.Finish()
	if err != nil || size != uint64(out.Len()) {
		t.Fatalf("ZIP64 output size %d: %v", size, err)
	}
	z := zipInspection{t, out.Bytes()}
	end := size - 22
	eocd := z.record(end, 22, 0x06054b50)
	locator := z.record(end-20, 20, 0x07064b50)
	pos := u64(locator[8:])
	zip64 := z.record(pos, 56, 0x06064b50)
	if pos+56 != end-20 || u32(locator[4:]) != 0 || u32(locator[16:]) != 1 ||
		u64(zip64[4:]) != 44 || u16(zip64[14:]) != VersionZip64 ||
		u64(zip64[24:]) != max16 || u64(zip64[32:]) != max16 ||
		u64(zip64[48:])+u64(zip64[40:]) != pos || u16(eocd[10:]) != max16 {
		t.Fatal("invalid ZIP64 end records")
	}
	r, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || len(r.File) != max16 {
		t.Fatalf("archive/zip could not read ZIP64 entries: %v", err)
	}

	s, err = New(io.Discard, WithEnableZip64(false))
	if err != nil {
		t.Fatal(err)
	}
	for range max16 - 1 {
		if err := s.AddDirectory("dir"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDirectory("overflow"); !errors.Is(err, ErrOverflow) {
		t.Fatalf("expected overflow with ZIP64 disabled: %v", err)
	}
}

func TestCoreDeflateLevelsDiffer(t *testing.T) {
	payload := bytes.Repeat([]byte("zipstream deflate level verification payload 0123456789\n"), 200)
	clock := func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	encode := func(level int) ([]byte, uint64) {
		var out bytes.Buffer
		s, err := New(&out, WithDefaultCompressionMethod(Deflate), WithDefaultDeflateLevel(level), WithClock(clock))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddFile("sample.txt", payload); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Finish(); err != nil {
			t.Fatal(err)
		}
		r, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatal(err)
		}
		rc, err := r.File[0].Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || !bytes.Equal(got, payload) {
			t.Fatalf("level %d roundtrip failed: %v", level, err)
		}
		return out.Bytes(), r.File[0].CompressedSize64
	}

	level0, comp0 := encode(0)
	level1, comp1 := encode(1)
	level9, comp9 := encode(9)
	if comp0 < uint64(len(payload)) {
		t.Fatalf("level 0 unexpectedly shrank payload: %d < %d", comp0, len(payload))
	}
	if comp1 >= comp0 || comp1 >= uint64(len(payload))/4 {
		t.Fatalf("level 1 did not compress repetitive payload: comp1=%d comp0=%d payload=%d", comp1, comp0, len(payload))
	}
	if comp9 >= comp0 || comp9 >= uint64(len(payload))/4 {
		t.Fatalf("level 9 did not compress repetitive payload: comp9=%d comp0=%d payload=%d", comp9, comp0, len(payload))
	}
	if bytes.Equal(level0, level1) || bytes.Equal(level0, level9) {
		t.Fatal("level 0 output matched compressed level output")
	}
}
