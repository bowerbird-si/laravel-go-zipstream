//go:build linux

package zipstream

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRegularOpenRejectsFIFO(t *testing.T) {
	root := t.TempDir()
	fifo := filepath.Join(root, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := OpenRegularInRoots(fifo, []string{root})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrFileNotReadable) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("opening FIFO blocked")
	}
}
