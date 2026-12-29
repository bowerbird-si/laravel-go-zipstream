package zipstream

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRegularFilesAndRoots(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "regular")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	mtime := fixedTime.Truncate(time.Second)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	f, info, err := OpenRegularInRoots(path, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 4 || !info.ModTime().Equal(mtime) {
		t.Errorf("unexpected stat: %v", info)
	}
	f.Close()
	if _, _, err := OpenRegularInRoots(filepath.Join(outside, "file"), []string{root}); !errors.Is(err, ErrPathNotAllowed) {
		t.Fatal(err)
	}
	if _, _, err := OpenRegularInRoots(filepath.Join(root, "missing"), []string{root}); !errors.Is(err, ErrFileNotFound) {
		t.Fatal(err)
	}
	if _, _, err := openRegularFile(path + "\x00"); !errors.Is(err, ErrFileNotReadable) {
		t.Fatal(err)
	}
	if _, _, err := openRegularFile(root); !errors.Is(err, ErrFileNotReadable) {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "file"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(path, link); err == nil {
		if _, _, err := openRegularFile(link); !errors.Is(err, ErrFileNotReadable) {
			t.Fatal(err)
		}
		if _, _, err := OpenRegularInRoots(link, []string{root}); !errors.Is(err, ErrFileNotReadable) {
			t.Fatal(err)
		}
	}
	escape := filepath.Join(root, "escape")
	if err := os.Symlink(outside, escape); err == nil {
		if file, _, err := OpenRegularInRoots(filepath.Join(escape, "file"), []string{root}); err == nil {
			file.Close()
			t.Fatal("escaped allowed root")
		}
		if file, err := CreateAtomicFile(filepath.Join(escape, "new"), []string{root}); err == nil {
			_ = file.Abort()
			t.Fatal("created output outside allowed root")
		}
	}

	var out bytes.Buffer
	s := newTestStream(t, &out, WithOperationMode(ModeSimulateStrict), WithDefaultCompressionMethod(Store))
	if err := s.AddFileFromPath("entry", path); err != nil {
		t.Fatal(err)
	}
	n, err := s.Finish()
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ExecuteSimulation()
	if err != nil || got != n {
		t.Fatalf("simulation %d, replay %d, %v", n, got, err)
	}
	entry := validateArchive(t, out.Bytes()).File[0]
	assertEntry(t, entry, "entry", "", Store, []byte("data"))
	packed, err := DateTimeToDOSTime(info.ModTime())
	if err != nil || uint32(entry.ModifiedDate)<<16|uint32(entry.ModifiedTime) != packed {
		t.Errorf("entry did not preserve the file's DOS timestamp")
	}
}

func TestAtomicFileAndTeeOutput(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "archive.zip")
	allowed := []string{root}
	cache, err := CreateAtomicFile(target, allowed)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Abort()
	var primary testOutput
	tee := NewTeeOutput(&primary, cache)
	s := newTestStream(t, tee, WithFlushOutput(true))
	if err := s.AddFile("x", []byte("test")); err != nil {
		t.Fatal(err)
	}
	n, err := s.Finish()
	if err != nil || n != tee.BytesWritten() || primary.flushes == 0 {
		t.Fatalf("write %d %v, tee %d flushes %d", n, err, tee.BytesWritten(), primary.flushes)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination visible before close: %v", err)
	}
	if err := tee.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(data, primary.Bytes()) {
		t.Fatalf("cache bytes differ: %v", err)
	}

	cache, err = CreateAtomicFile(target, nil)
	if err != nil {
		t.Fatal(err)
	}
	tee = NewTeeOutput(io.Discard, cache)
	s = newTestStream(t, tee)
	if err := s.AddFileFromReader("error", errorReader{}); !errors.Is(err, ErrFileNotReadable) {
		t.Fatal(err)
	}
	if _, err := cache.Write(nil); !errors.Is(err, ErrNotWritable) {
		t.Fatal("stream error did not abort output")
	}
	after, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(after, data) {
		t.Fatal("failed archive changed existing cache")
	}

	cache, err = CreateAtomicFile(target, allowed)
	if err != nil {
		t.Fatal(err)
	}
	tee = NewTeeOutput(shortWriter{}, cache)
	if n, err := tee.Write([]byte("short")); n != 1 || !errors.Is(err, io.ErrShortWrite) || tee.BytesWritten() != 1 {
		t.Fatalf("short write: %d, %v, total %d", n, err, tee.BytesWritten())
	}
	if err := tee.Close(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(target) {
		t.Fatalf("temporary output leak: %v %v", entries, err)
	}
}

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) { return 1, nil }

func TestAtomicFileRefusesSymlink(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "link")
	target := filepath.Join(root, "live.zip")
	cache, err := CreateAtomicFile(link, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Abort()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := cache.Close(); !errors.Is(err, ErrNotWritable) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("atomic output followed symlink")
	}
	if _, err := CreateAtomicFile(link, nil); !errors.Is(err, ErrNotWritable) {
		t.Fatal(err)
	}
}

func TestOpenFileErrorCause(t *testing.T) {
	root := t.TempDir()
	_, _, err := OpenRegularInRoots(filepath.Join(root, "input.txt"), []string{root})
	var cause *os.PathError
	if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &cause) || err.Error() != "open file: file not found" {
		t.Fatalf("open result: %v", err)
	}
}
