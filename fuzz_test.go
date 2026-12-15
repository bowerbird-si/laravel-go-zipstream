package zipstream

import (
	"bytes"
	"errors"
	"math"
	"net/netip"
	"strings"
	"testing"
)

func FuzzFilterFilename(f *testing.F) {
	for _, seed := range []string{
		"archive.txt", "/docs/report.pdf", "../file", `x\..\file`, "C:/file", "/a:x", "/", "",
		"a\x00b", "a\x7fb", "a\xffb", "café", "CONIN$", "CONOUT$", "COM\u00b9.txt", "LPT\u00b2.log", "CON .txt", "a.", "a ",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		got, err := FilterFilename(name)
		if err != nil {
			if !errors.Is(err, ErrInvalidFileName) {
				t.Fatal(err)
			}
			return
		}
		assertSafeName(t, got)
	})
}

func FuzzNormalizeZipPath(f *testing.F) {
	for _, seed := range []string{"", "/", "/folder//name", "a/../b", `a\..\b`, "a/‥/b", "a/中文/b", "café/Ч_Ɯ_☺.txt", "foo\x00bar", "Ƈ:root", "docs/"} {
		f.Add(seed, false)
		f.Add(seed, true)
	}
	f.Fuzz(func(t *testing.T, path string, ascii bool) {
		got, err := NormalizeZipPath(path, ascii)
		if err != nil {
			if !errors.Is(err, ErrInvalidFileName) {
				t.Fatal(err)
			}
			return
		}
		assertSafeName(t, got)
		if strings.Contains(got, "//") || (ascii && strings.IndexFunc(got, func(r rune) bool { return r > 127 }) >= 0) {
			t.Fatalf("unexpected normalized name %q", got)
		}
	})
}

func assertSafeName(t *testing.T, got string) {
	t.Helper()
	if got == "" || len(got) > max16 || strings.HasPrefix(got, "/") || strings.ContainsAny(got, `\:*?"<>|`) {
		t.Fatalf("unsafe entry name %q", got)
	}
	for _, r := range got {
		if r < 0x20 || r == 0x7f {
			t.Fatalf("control in entry name %q", got)
		}
	}
	for part := range strings.SplitSeq(got, "/") {
		if part == "." || part == ".." || hasUnsafeSegmentName(part) {
			t.Fatalf("unsafe segment %q in entry name %q", part, got)
		}
	}
}

func FuzzHTTPHeaders(f *testing.F) {
	f.Add("my files.zip", "attachment", "application/zip")
	f.Add("café\r\n.zip", "attachment", "application/x-zip")
	f.Add("bad\x00\xff", "inline", "text/plain\r\n")
	f.Add("", "attachment\r\n", "application/zip")
	f.Add("'\";\\", "inline", "")
	f.Fuzz(func(t *testing.T, name, disposition, contentType string) {
		h, err := HTTPHeaders(name, disposition, contentType)
		if err != nil {
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatal(err)
			}
			return
		}
		for k, values := range h {
			for _, value := range values {
				if hasControl(value) {
					t.Fatalf("%s includes a control byte", k)
				}
			}
		}
	})
}

func FuzzValidateRemoteURL(f *testing.F) {
	for _, seed := range []string{
		"https://example.com/data", "http://example.com", "//example.com/path", "file:///tmp/data", "",
		"https://localhost", "https://[::1]:443", "https://[::ffff:127.0.0.1]", "https://[fe80::1%25eth0]",
		"https://169.254.169.254", "https://168.63.129.16", "https://[2001:2::1]/", "https://[5f00::1]/",
		"https://example.com:65536", "https://u:p@example.com/?token=x", "https://example.com./",
	} {
		f.Add(seed, true, false)
	}
	f.Add("https://example.com", false, false)
	f.Add("http://example.com", true, true)
	f.Fuzz(func(t *testing.T, raw string, enabled, allowHTTP bool) {
		u, err := ValidateRemoteURL(raw, RemotePolicy{AllowRemoteURLs: enabled, AllowInsecureHTTP: allowHTTP})
		if !enabled {
			if !errors.Is(err, ErrRemoteDisabled) {
				t.Fatal("disabled policy accepted input")
			}
			return
		}
		if err != nil {
			if !errors.Is(err, ErrRemoteBlocked) {
				t.Fatal(err)
			}
			return
		}
		if u.User != nil || u.Hostname() == "" || u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
			t.Fatal("accepted an unsafe URL")
		}
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && IsBlockedIP(ip) {
			t.Fatal("accepted a blocked literal address")
		}
	})
}

func FuzzStreamRoundTrip(f *testing.F) {
	f.Add("test", []byte("hello"), false, false, false, uint8(6))
	f.Add("café.txt", []byte{0, 255}, true, true, true, uint8(1))
	f.Add("data.bin", []byte{}, true, false, true, uint8(0))
	f.Add("../bad", []byte("rejected"), true, true, true, uint8(9))
	f.Add("sub/dir/", []byte{}, false, true, false, uint8(0))
	f.Add("bad\xff.txt", []byte("raw name"), false, true, true, uint8(9))
	f.Fuzz(func(t *testing.T, input string, data []byte, deflate, zero, zip64 bool, level uint8) {
		if len(data) > 128*1024 || len(input) > math.MaxUint16 {
			t.Skip()
		}
		var out bytes.Buffer
		method := Store
		if deflate {
			method = Deflate
		}
		s := newTestStream(t, &out, WithEnableZip64(zip64), WithDefaultEnableZeroHeader(zero),
			WithDefaultCompressionMethod(method), WithDefaultDeflateLevel(int(level%11)-1))
		name, err := FilterFilename(input)
		if err != nil {
			if err := s.AddFile(input, data); !errors.Is(err, ErrInvalidFileName) {
				t.Fatal(err)
			}
			return
		}
		if strings.HasSuffix(name, "/") {
			data = nil
			method = Store
			err = s.AddDirectory(input)
		} else {
			err = s.AddFile(input, data)
		}
		if err != nil {
			t.Fatal(err)
		}
		n, err := s.Finish()
		if err != nil || n != uint64(out.Len()) {
			t.Fatalf("finish %d, %v", n, err)
		}
		archive := validateArchive(t, out.Bytes())
		assertEntry(t, archive.File[0], name, "", method, data)
	})
}
