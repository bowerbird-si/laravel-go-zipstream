package zipstream

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

var fixedTime = time.Date(2026, 12, 15, 13, 30, 42, 0, time.UTC)

func clockOption() Option { return WithClock(func() time.Time { return fixedTime }) }

func newTestStream(t *testing.T, w io.Writer, opts ...Option) *Stream {
	t.Helper()
	s, err := New(w, append([]Option{clockOption()}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validateArchive(t *testing.T, data []byte) *zip.Reader {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func assertEntry(t *testing.T, file *zip.File, name, comment string, method CompressionMethod, data []byte) {
	t.Helper()
	if file.Name != name || file.Comment != comment || file.Method != uint16(method) {
		t.Fatalf("entry metadata = %q, %q, %d", file.Name, file.Comment, file.Method)
	}
	reader, err := file.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("entry payload length %d, want %d, error %v", len(got), len(data), err)
	}
}

func TestStreamRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte("ZIP payload "), 8192)
	for _, method := range []CompressionMethod{Store, Deflate} {
		for _, zip64 := range []bool{false, true} {
			for _, zero := range []bool{false, true} {
				for _, level := range []int{-1, 0, 1, 6, 9} {
					t.Run(fmt.Sprintf("%s/zip64=%t/zero=%t/level=%d", method, zip64, zero, level), func(t *testing.T) {
						var output bytes.Buffer
						s := newTestStream(t, &output, WithEnableZip64(zip64), WithDefaultEnableZeroHeader(zero),
							WithDefaultCompressionMethod(method), WithDefaultDeflateLevel(level), WithComment("archive"))
						if err := s.AddDirectory("docs", FileCompressionMethod(Deflate), ZeroHeader(true), ExactSize(5)); err != nil {
							t.Fatal(err)
						}
						if err := s.AddFile("/docs/café.txt", payload, FileComment("entry")); err != nil {
							t.Fatal(err)
						}
						if err := s.AddFile("empty", nil, ExactSize(0)); err != nil {
							t.Fatal(err)
						}
						size, err := s.Finish()
						if err != nil || size != uint64(output.Len()) {
							t.Fatalf("finish %d, %v, output %d", size, err, output.Len())
						}
						archive := validateArchive(t, output.Bytes())
						if archive.Comment != "archive" || len(archive.File) != 3 {
							t.Fatalf("archive comment %q, entries %d", archive.Comment, len(archive.File))
						}
						assertEntry(t, archive.File[0], "docs/", "", Store, nil)
						assertEntry(t, archive.File[1], "docs/café.txt", "entry", method, payload)
						assertEntry(t, archive.File[2], "empty", "", method, nil)
					})
				}
			}
		}
	}
}

func TestHeaderRecords(t *testing.T) {
	for _, test := range []struct {
		name           string
		zip64, zero    bool
		wantVersion    uint16
		wantLocalExtra []byte
		descriptor     int
	}{
		{"zip32-data-descriptor", false, true, VersionStore, []byte{0x53, 0x56, 0, 0}, 16},
		{"forced-zip64-local-header", true, true, VersionZip64,
			[]byte{1, 0, 16, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x53, 0x56, 0, 0}, 24},
		{"two-pass-zip32", true, false, VersionStore, []byte{0x53, 0x56, 0, 0}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			s := newTestStream(t, &out, WithDefaultCompressionMethod(Store), WithEnableZip64(test.zip64), WithDefaultEnableZeroHeader(test.zero))
			if err := s.AddFile("f", []byte("hi")); err != nil {
				t.Fatal(err)
			}
			dataEnd := out.Len()
			if _, err := s.Finish(); err != nil {
				t.Fatal(err)
			}
			b := out.Bytes()
			u16, u32 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32
			if u32(b) != 0x04034b50 || u16(b[4:]) != test.wantVersion || u16(b[26:]) != 1 {
				t.Fatalf("invalid local header %x", b[:30])
			}
			if extra := b[31 : 31+u16(b[28:])]; !bytes.Equal(extra, test.wantLocalExtra) {
				t.Fatalf("local extra %x, want %x", extra, test.wantLocalExtra)
			}
			if test.zip64 && test.zero && (u32(b[18:]) != max32 || u32(b[22:]) != max32) {
				t.Fatal("forced ZIP64 must reserve both local size fields")
			}
			if test.descriptor != 0 && u32(b[dataEnd-test.descriptor:]) != 0x08074b50 {
				t.Fatal("missing data descriptor")
			}
			c := b[dataEnd:]
			if u32(c) != 0x02014b50 || u16(c[4:]) != VersionMadeBy || u16(c[6:]) != test.wantVersion ||
				u32(c[20:]) != 2 || u32(c[24:]) != 2 || u16(c[30:]) != 0 || u32(c[38:]) != 32 {
				t.Fatalf("central directory mismatch: %x", c[:46])
			}
			if u32(c[47:]) != 0x06054b50 {
				t.Fatal("small archive must end with standard EOCD")
			}
		})
	}

	h := entryHeader{name: "x", comment: "comment", version: VersionStore, offset: max32}
	stats := fileStats{compressed: max32 + 2, uncompressed: max32 + 2}
	local, err := h.local(stats, true)
	// APPNOTE 4.5.3: LFH ZIP64 extra field carries only original+compressed sizes (20 bytes), never offset.
	if err != nil || len(local) != 51 || binary.LittleEndian.Uint16(local[28:]) != 20 || h.version != VersionZip64 {
		t.Fatalf("synthetic large local: %x, %v", local, err)
	}
	cd, err := h.central(stats)
	if err != nil {
		t.Fatal(err)
	}
	u64 := binary.LittleEndian.Uint64
	if binary.LittleEndian.Uint16(cd[30:]) != 28 ||
		u64(cd[51:]) != max32+2 || u64(cd[59:]) != max32+2 || u64(cd[67:]) != max32 {
		t.Fatalf("synthetic large central extra: %x", cd)
	}
	// Exact 0xFFFFFFFF size requires ZIP64 (sentinel boundary).
	if _, err := (&entryHeader{name: "x", version: VersionStore}).local(fileStats{compressed: max32, uncompressed: 10}, false); !errors.Is(err, ErrOverflow) {
		t.Fatalf("ZIP32 sentinel size boundary: %v", err)
	}
	if _, err := h.local(stats, false); !errors.Is(err, ErrOverflow) {
		t.Fatalf("ZIP32 oversized header: %v", err)
	}
}

func TestEndRecordsBoundaries(t *testing.T) {
	for _, test := range []struct{ count, offset, size uint64 }{
		{max16, 0, 41}, {1, max32, 41}, {1, 8, max32},
	} {
		b, err := endRecords(test.count, test.offset, test.size, "", true)
		u64 := binary.LittleEndian.Uint64
		u32 := binary.LittleEndian.Uint32
		if err != nil || len(b) != 98 || u32(b) != 0x06064b50 || u64(b[32:]) != test.count ||
			u64(b[40:]) != test.size || u64(b[48:]) != test.offset || u32(b[56:]) != 0x07064b50 ||
			u64(b[64:]) != test.offset+test.size || u32(b[76:]) != 0x06054b50 {
			t.Fatalf("ZIP64 end records %x, %v", b, err)
		}
		if _, err := endRecords(test.count, test.offset, test.size, "", false); !errors.Is(err, ErrOverflow) {
			t.Fatalf("ZIP32 overflow %v", err)
		}
	}
	b, err := endRecords(max16-1, max32-1, max32-1, "", true)
	if err != nil || len(b) != 22 {
		t.Fatalf("ZIP32 boundary %x, %v", b, err)
	}
	if _, err := endRecords(1, 0, 10, "spoofed PK\x05\x06 comment", true); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("EOCD signature in comment: %v", err)
	}
	if _, err := New(io.Discard, WithComment("bad PK\x05\x06")); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("New with EOCD signature in comment: %v", err)
	}
	// Boundary: 2-byte little-endian length 0x4b50 (19280) == "PK" followed by "\x05\x06".
	boundaryPK := "\x05\x06" + strings.Repeat("a", 0x4b50-2)
	if _, err := New(io.Discard, WithComment(boundaryPK)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("New with length+comment PK\\x05\\x06 boundary: %v", err)
	}
	if _, err := endRecords(1, 0, 10, boundaryPK, true); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("endRecords with length+comment PK\\x05\\x06 boundary: %v", err)
	}
	// Boundary: length 0x0050 (80) has high byte 0x00 and low byte 0x50 ("P"); length 0x5000 (20480) ends in 0x50 ("P") followed by "K\x05\x06".
	boundaryP := "K\x05\x06" + strings.Repeat("b", 0x5000-3)
	if _, err := New(io.Discard, WithComment(boundaryP)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("New with length-high-byte+comment P+K\\x05\\x06 boundary: %v", err)
	}
	var validOut bytes.Buffer
	vs := newTestStream(t, &validOut, WithComment("ordinary archive comment"))
	if err := vs.AddFile("ok.txt", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if _, err := vs.Finish(); err != nil {
		t.Fatal(err)
	}
	if zr := validateArchive(t, validOut.Bytes()); zr.Comment != "ordinary archive comment" {
		t.Fatalf("archive comment mismatch: %q", zr.Comment)
	}
	if _, err := endRecords(1, math.MaxUint64, 1, "", true); !errors.Is(err, ErrOverflow) {
		t.Fatalf("end records arithmetic: %v", err)
	}
}

func TestSimulation(t *testing.T) {
	for _, mode := range []OperationMode{ModeSimulateStrict, ModeSimulateLax} {
		for _, zero := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", mode, zero), func(t *testing.T) {
				var out, normal bytes.Buffer
				headers, opens, closes := 0, 0, 0
				method := Store
				if mode == ModeSimulateLax {
					method = Deflate
				}
				build := func(w io.Writer, m OperationMode, callback bool) *Stream {
					s := newTestStream(t, w, WithOperationMode(m), WithDefaultCompressionMethod(method),
						WithDefaultEnableZeroHeader(zero), WithSendHTTPHeaders(callback),
						WithHTTPHeaderCallback(func(string, string) { headers++ }))
					if m != ModeNormal {
						if _, err := s.ExecuteSimulation(); !errors.Is(err, ErrSimulationNotFinished) {
							t.Fatal(err)
						}
					}
					if err := s.AddDirectory("dir"); err != nil {
						t.Fatal(err)
					}
					if err := s.AddFile("dir/a", []byte("payload"), MaxSize(4)); err != nil {
						t.Fatal(err)
					}
					err := s.AddFileFromCallback("b", func() (io.ReadCloser, error) {
						opens++
						return countedReader{Reader: bytes.NewReader([]byte("callback")), close: func() { closes++ }}, nil
					}, ExactSize(8))
					if err != nil {
						t.Fatal(err)
					}
					return s
				}
				s := build(&out, mode, true)
				before := 0
				if mode == ModeSimulateLax {
					before = 1
				}
				prediction, err := s.Finish()
				if err != nil || headers != 0 || out.Len() != 0 || opens != before || closes != opens {
					t.Fatalf("simulate %d %v, writes %d, headers %d, opens %d, closes %d", prediction, err, out.Len(), headers, opens, closes)
				}
				err = s.AddFile("too-late", nil)
				if !errors.Is(err, ErrArchiveFinished) {
					t.Fatal(err)
				}
				got, err := s.ExecuteSimulation()
				if err != nil || got != prediction || got != uint64(out.Len()) || headers != 4 || opens != before+1 || closes != opens {
					t.Fatalf("replayed %d, predicted %d, err %v, opens %d, closes %d, headers %d", got, prediction, err, opens, closes, headers)
				}
				if _, err := build(&normal, ModeNormal, false).Finish(); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(out.Bytes(), normal.Bytes()) {
					t.Fatal("replay bytes differ from normal output")
				}
			})
		}
	}
}

type countedReader struct {
	*bytes.Reader
	close func()
}

func (r countedReader) Close() error { r.close(); return nil }

func TestSimulationSourceErrors(t *testing.T) {
	s := newTestStream(t, io.Discard, WithOperationMode(ModeSimulateStrict), WithDefaultCompressionMethod(Store))
	if err := s.AddFileFromReader("unknown", strings.NewReader("text")); !errors.Is(err, ErrSimulationFileUnknown) {
		t.Fatal(err)
	}
	if err := s.AddFile("deflated", nil, FileCompressionMethod(Deflate)); !errors.Is(err, ErrSimulationFileUnknown) {
		t.Fatal(err)
	}
	if err := s.AddFileFromCallback("early-eof", func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("x")), nil
	}, ExactSize(2)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteSimulation(); !errors.Is(err, ErrFileSizeIncorrect) {
		t.Fatal(err)
	}

	s = newTestStream(t, io.Discard, WithOperationMode(ModeSimulateLax))
	if err := s.AddFileFromReader("one-shot", io.LimitReader(strings.NewReader("text"), 4)); !errors.Is(err, ErrStreamNotSeekable) {
		t.Fatal(err)
	}
	r := strings.NewReader("prefixPAYLOAD")
	if _, err := r.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := s.AddFileFromReader("seekable", r); err != nil {
		t.Fatal(err)
	}
	if pos, _ := r.Seek(0, io.SeekCurrent); pos != 6 {
		t.Fatalf("simulation changed reader position to %d", pos)
	}
	if _, err := s.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecuteSimulation(); err != nil {
		t.Fatal(err)
	}

	s = newTestStream(t, io.Discard, WithOperationMode(ModeSimulateLax), WithDefaultCompressionMethod(Store))
	payload := "one"
	if err := s.AddFileFromCallback("varying", func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(payload)), nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(); err != nil {
		t.Fatal(err)
	}
	payload = "longer"
	if _, err := s.ExecuteSimulation(); !errors.Is(err, ErrFileSizeIncorrect) {
		t.Fatal(err)
	}
}

func TestLimitsAndReadErrors(t *testing.T) {
	var out bytes.Buffer
	s := newTestStream(t, &out, WithDefaultCompressionMethod(Store), WithMaxEntries(1))
	if err := s.AddFile("x", nil, ExactSize(-1)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
	if err := s.AddFile("x", nil, ExactSize(2), MaxSize(1)); !errors.Is(err, ErrFileSizeIncorrect) {
		t.Fatal(err)
	}
	if err := s.AddFileFromReader("x", io.LimitReader(strings.NewReader("ab"), 1), ZeroHeader(false)); !errors.Is(err, ErrStreamNotSeekable) {
		t.Fatal(err)
	}
	if err := s.AddFile("x", []byte("bytes"), MaxSize(2)); err != nil {
		t.Fatal(err)
	}
	if err := s.AddFile("y", nil); !errors.Is(err, ErrLimitExceeded) {
		t.Fatal(err)
	}
	if _, err := s.Finish(); err != nil {
		t.Fatal(err)
	}
	assertEntry(t, validateArchive(t, out.Bytes()).File[0], "x", "", Store, []byte("by"))
	if _, err := s.Finish(); !errors.Is(err, ErrArchiveFinished) {
		t.Fatal(err)
	}

	s = newTestStream(t, io.Discard, WithMaxCentralDirectoryBytes(1024))
	if err := s.AddFile("x", nil, FileComment(strings.Repeat("x", 1024))); !errors.Is(err, ErrLimitExceeded) {
		t.Fatal(err)
	}
	if err := s.AddFile("x", nil, FileComment(strings.Repeat("x", 65536))); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
	s = newTestStream(t, io.Discard, WithDefaultCompressionMethod(Store), WithMaxArchiveBytes(24))
	if err := s.AddFile("x", nil); !errors.Is(err, ErrLimitExceeded) {
		t.Fatal(err)
	}
	if n, err := s.Finish(); err != nil || n != 22 {
		t.Fatalf("empty archive %d %v", n, err)
	}

	s = newTestStream(t, io.Discard, WithOperationMode(ModeSimulateStrict), WithDefaultCompressionMethod(Store))
	if err := s.AddFileFromReader("large", strings.NewReader(""), ExactSize(max32+1)); err != nil {
		t.Fatal(err)
	}
	if err := s.AddFile("past-zip32-offset", nil, ZeroHeader(false)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Finish(); err != nil || n <= max32 {
		t.Fatalf("large simulation %d %v", n, err)
	}
	s.offset = math.MaxUint64
	if err := s.checkAdvance(1); !errors.Is(err, ErrOverflow) {
		t.Fatal(err)
	}

	s = newTestStream(t, io.Discard, WithDefaultCompressionMethod(Store))
	if err := s.AddFileFromReader("broken", errorReader{}); !errors.Is(err, ErrFileNotReadable) {
		t.Fatal(err)
	}
	if _, err := s.Finish(); !errors.Is(err, ErrArchiveFinished) {
		t.Fatal(err)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

type testOutput struct {
	bytes.Buffer
	flushes  int
	flushErr error
}

func (w *testOutput) Flush() error { w.flushes++; return w.flushErr }

func TestHTTPHeaderCallbackAndFlush(t *testing.T) {
	var out testOutput
	got := make(http.Header)
	s := newTestStream(t, &out, WithSendHTTPHeaders(true), WithFlushOutput(true),
		WithOutputName("my files.zip"), WithHTTPHeaderCallback(func(k, v string) {
			if out.Len() != 0 {
				t.Error("headers emitted after the first write")
			}
			got.Add(k, v)
		}))
	copy, err := s.HTTPHeaders()
	if err != nil {
		t.Fatal(err)
	}
	copy.Del("Content-Type")
	if _, err := s.Finish(); err != nil {
		t.Fatal(err)
	}
	if out.flushes != 1 || len(got) != 4 || got.Get("Content-Type") == "" ||
		got.Get("Cache-Control") != "private, no-store" || got.Get("Pragma") != "" ||
		got.Get("Content-Disposition") != "attachment; filename*=UTF-8''my%20files.zip" {
		t.Fatalf("flushes %d, headers %v", out.flushes, got)
	}
	out.flushErr = io.ErrClosedPipe
	s = newTestStream(t, &out, WithFlushOutput(true))
	if _, err := s.Finish(); !errors.Is(err, ErrNotWritable) || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}
