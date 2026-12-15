package zipstream

import (
	"errors"
	"io"
	"math"
	"os"
)

// TeeOutput writes ZIP bytes to a primary output and an optional cache.
// Close commits the cache and leaves the primary writer open.
type TeeOutput struct {
	primary io.Writer
	cache   io.WriteCloser
	bytes   uint64
	closed  bool
	result  error
}

// NewTeeOutput wraps an output and optional cache, such as a file from CreateAtomicFile.
func NewTeeOutput(primary io.Writer, cache io.WriteCloser) *TeeOutput {
	return &TeeOutput{primary: primary, cache: cache}
}

// BytesWritten reports bytes accepted by the primary writer.
func (t *TeeOutput) BytesWritten() uint64 { return t.bytes }

// Write forwards bytes to the primary output and the cache.
func (t *TeeOutput) Write(p []byte) (int, error) {
	if t.closed {
		return 0, failure("write tee", ErrNotWritable, "", os.ErrClosed)
	}
	if t.primary == nil {
		t.result = errors.Join(failure("write tee", ErrNotWritable, "nil primary writer", nil), t.Abort())
		return 0, t.result
	}
	if uint64(len(p)) > math.MaxUint64-t.bytes {
		t.result = errors.Join(failure("write tee", ErrOverflow, "", nil), t.Abort())
		return 0, t.result
	}
	n, err := t.primary.Write(p)
	if n >= 0 && n <= len(p) {
		t.bytes += uint64(n)
	}
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err == nil && t.cache != nil {
		var cached int
		cached, err = t.cache.Write(p)
		if err == nil && cached != n {
			err = io.ErrShortWrite
		}
	}
	if err != nil {
		t.result = errors.Join(failure("write tee", ErrNotWritable, "", err), t.Abort())
		return n, t.result
	}
	return n, nil
}

// Flush forwards flushing to the primary output if supported.
func (t *TeeOutput) Flush() error {
	if t.closed {
		return failure("flush tee", ErrNotWritable, "", os.ErrClosed)
	}
	if err := flushWriter(t.primary); err != nil {
		t.result = errors.Join(failure("flush tee", ErrNotWritable, "", err), t.Abort())
		return t.result
	}
	return nil
}

func flushWriter(w io.Writer) error {
	switch flusher := w.(type) {
	case interface{ Flush() error }:
		return flusher.Flush()
	case interface{ Flush() }:
		flusher.Flush()
	}
	return nil
}

// Close closes the cache. An atomic cache is published by this call.
func (t *TeeOutput) Close() error {
	if !t.closed {
		t.closed = true
		if t.cache != nil {
			t.result = t.cache.Close()
		}
	}
	return t.result
}

// Abort discards an atomic cache or closes a cache that supports only io.Closer.
func (t *TeeOutput) Abort() error {
	if !t.closed {
		t.closed = true
		switch cache := t.cache.(type) {
		case interface{ Abort() error }:
			t.result = cache.Abort()
		case io.Closer:
			t.result = cache.Close()
		}
	}
	return t.result
}
