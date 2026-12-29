// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	"go.laravel.com/storage"
)

var (
	// ErrFilenameMissing corresponds to PHP FilenameMissingException.
	ErrFilenameMissing = errors.New("a ZIP path is required for this source")
	// ErrUnsupportedSource corresponds to PHP UnsupportedFileException.
	ErrUnsupportedSource = errors.New("unsupported ZIP source")
	// ErrUnsupportedDisk corresponds to PHP UnsupportedDiskException.
	ErrUnsupportedDisk = errors.New("unsupported storage disk")
)

// Source represents PHP's STS\ZipStream\Contracts\FileContract. Open transfers
// ownership of the reader to the builder, which closes it after use.
type Source interface {
	// SourceKey returns PHP File::getSource for fingerprinting.
	SourceKey() string
	// ZipPath and SetZipPath correspond to PHP File::getZipPath and File::setZipPath.
	ZipPath() string
	SetZipPath(path string)
	// Comment and SetComment correspond to PHP File::getComment and File::setComment.
	Comment() string
	SetComment(comment string)
	// CompressionMethod returns the override from PHP File::compressionMethod, if set.
	CompressionMethod() (zipstream.CompressionMethod, bool)
	// SetCompressionMethod sets PHP File's compressionMethod option.
	SetCompressionMethod(m zipstream.CompressionMethod)
	// Filesize returns PHP File::getFilesize and whether the size is available.
	Filesize(ctx context.Context) (int64, bool, error)
	// SetFilesize corresponds to PHP File::setFilesize.
	SetFilesize(size int64)
	// HasKnownFilesize corresponds to PHP File::hasKnownFilesize.
	HasKnownFilesize() bool
	// CanPredictSize corresponds to PHP File::canPredictZipDataSize.
	CanPredictSize(ctx context.Context) bool
	// LastModified supplies the ZIP entry's modification time.
	LastModified(ctx context.Context) time.Time
	// Open corresponds to PHP File::getReadableStream.
	Open(ctx context.Context) (io.ReadCloser, error)
}

// SourceOption configures a built-in source, as in PHP File's setters and options.
type SourceOption func(*fileOptions)

// WithSourceComment sets the entry comment, as in PHP File::setComment.
func WithSourceComment(comment string) SourceOption {
	return func(f *fileOptions) { f.SetComment(comment) }
}

// WithSourceCompression sets the PHP File compressionMethod option.
func WithSourceCompression(m zipstream.CompressionMethod) SourceOption {
	return func(f *fileOptions) { f.SetCompressionMethod(m) }
}

// WithSourceFilesize sets the size in bytes, as in PHP File::setFilesize.
func WithSourceFilesize(size int64) SourceOption {
	return func(f *fileOptions) { f.SetFilesize(size) }
}

// WithSourceLastModified supplies the ZIP entry's modification timestamp.
func WithSourceLastModified(t time.Time) SourceOption {
	return func(f *fileOptions) { f.modified = t }
}

type fileOptions struct {
	key, name, comment string
	method             zipstream.CompressionMethod
	methodSet          bool
	size               int64
	sizeSet            bool
	modified           time.Time
}

func sourceOptions(key, name string, opts []SourceOption) fileOptions {
	f := fileOptions{key: key, name: name}
	for _, opt := range opts {
		if opt != nil {
			opt(&f)
		}
	}
	return f
}

// SourceKey returns PHP File::getSource for fingerprinting.
func (f *fileOptions) SourceKey() string { return f.key }

// ZipPath returns PHP File::getZipPath before builder normalization.
func (f *fileOptions) ZipPath() string { return f.name }

// SetZipPath sets the archive path as in PHP File::setZipPath.
func (f *fileOptions) SetZipPath(path string) { f.name = path }

// Comment returns PHP File::getComment.
func (f *fileOptions) Comment() string { return f.comment }

// SetComment sets the entry comment as in PHP File::setComment.
func (f *fileOptions) SetComment(comment string) { f.comment = comment }

// CompressionMethod returns the configured PHP File compressionMethod option.
func (f *fileOptions) CompressionMethod() (zipstream.CompressionMethod, bool) {
	return f.method, f.methodSet
}

// SetCompressionMethod sets the PHP File compressionMethod option.
func (f *fileOptions) SetCompressionMethod(m zipstream.CompressionMethod) {
	f.method, f.methodSet = m, true
}

// SetFilesize sets the byte count as in PHP File::setFilesize.
func (f *fileOptions) SetFilesize(size int64) { f.size, f.sizeSet = size, true }

// HasKnownFilesize reports a stored byte count, as in PHP File::hasKnownFilesize.
func (f *fileOptions) HasKnownFilesize() bool { return f.sizeSet }

// LastModified returns the override timestamp for the ZIP entry.
func (f *fileOptions) LastModified(context.Context) time.Time { return f.modified }

// RawFile is an in-memory PHP TempFile source.
type RawFile struct {
	fileOptions
	data []byte
}

// NewRawFile creates a PHP TempFile for data, for example NewRawFile(data, "notes.txt").
func NewRawFile(data []byte, zipPath string, opts ...SourceOption) (*RawFile, error) {
	if zipPath == "" {
		return nil, ErrFilenameMissing
	}
	return &RawFile{fileOptions: sourceOptions("", zipPath, opts), data: bytes.Clone(data)}, nil
}

// SourceKey returns the raw bytes as the source string, as in PHP TempFile.
func (f *RawFile) SourceKey() string { return string(f.data) }

// Filesize returns the size from PHP TempFile::calculateFilesize or its override.
func (f *RawFile) Filesize(context.Context) (int64, bool, error) {
	if f.sizeSet {
		return f.size, true, nil
	}
	return int64(len(f.data)), true, nil
}

// HasKnownFilesize reports that PHP TempFile::calculateFilesize can return
// the size directly from the in-memory data.
func (f *RawFile) HasKnownFilesize() bool { return true }

// CanPredictSize reports true, as in PHP TempFile::canPredictZipDataSize.
func (f *RawFile) CanPredictSize(context.Context) bool { return true }

// Open creates a fresh reader, as in PHP TempFile::buildReadableStream.
func (f *RawFile) Open(context.Context) (io.ReadCloser, error) {
	return seekReadCloser{ReadSeeker: bytes.NewReader(f.data)}, nil
}

// LocalFile is a regular filesystem source, as in PHP LocalFile.
type LocalFile struct {
	fileOptions
	roots []string
}

// NewLocalFile creates a PHP LocalFile source. An empty zipPath uses the basename.
func NewLocalFile(path, zipPath string, allowedRoots []string, opts ...SourceOption) (*LocalFile, error) {
	if path == "" {
		return nil, zipstream.ErrFileNotFound
	}
	if zipPath == "" {
		zipPath = filepath.Base(path)
	}
	return &LocalFile{fileOptions: sourceOptions(path, zipPath, opts), roots: append([]string(nil), allowedRoots...)}, nil
}

func (f *LocalFile) stat() (os.FileInfo, error) {
	reader, info, err := zipstream.OpenRegularInRoots(f.key, f.roots)
	if err != nil {
		return nil, err
	}
	return info, sourceError("close file", reader.Close())
}

// Filesize returns the size from PHP LocalFile::calculateFilesize or its override.
func (f *LocalFile) Filesize(context.Context) (int64, bool, error) {
	info, err := f.stat()
	if err != nil {
		return 0, false, err
	}
	if f.sizeSet {
		return f.size, true, nil
	}
	return info.Size(), true, nil
}

// CanPredictSize reports true, as in PHP LocalFile::canPredictZipDataSize.
func (f *LocalFile) CanPredictSize(context.Context) bool { return true }

// LastModified returns the override or the filesystem modification time.
func (f *LocalFile) LastModified(context.Context) time.Time {
	if !f.modified.IsZero() {
		return f.modified
	}
	if info, err := f.stat(); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

// Open opens a regular file as in PHP LocalFile::buildReadableStream.
func (f *LocalFile) Open(context.Context) (io.ReadCloser, error) {
	reader, _, err := zipstream.OpenRegularInRoots(f.key, f.roots)
	if err != nil {
		return nil, err
	}
	return sourceReader{reader}, nil
}

func sourceError(op string, err error) error {
	if err == nil || err == io.EOF {
		return err
	}
	return &zipstream.Error{Op: op, Kind: zipstream.ErrFileNotReadable, Err: err}
}

type sourceReader struct{ io.ReadSeekCloser }

func (r sourceReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeekCloser.Read(p)
	return n, sourceError("read file", err)
}
func (r sourceReader) Seek(offset int64, whence int) (int64, error) {
	n, err := r.ReadSeekCloser.Seek(offset, whence)
	return n, sourceError("seek file", err)
}
func (r sourceReader) Close() error { return sourceError("close file", r.ReadSeekCloser.Close()) }

// DiskFile represents PHP File::fromDisk for a Laravel storage disk.
type DiskFile struct {
	fileOptions
	disk       *storage.Disk
	sourcePath string
}

// NewDiskFile creates a PHP File::fromDisk source. An empty zipPath uses the basename.
func NewDiskFile(disk *storage.Disk, diskName, sourcePath, zipPath string, opts ...SourceOption) (*DiskFile, error) {
	if disk == nil {
		return nil, ErrUnsupportedDisk
	}
	if zipPath == "" {
		zipPath = path.Base(sourcePath)
	}
	key := sourcePath
	if diskName != "" {
		key = diskName + ":" + sourcePath
	}
	return &DiskFile{fileOptions: sourceOptions(key, zipPath, opts), disk: disk, sourcePath: sourcePath}, nil
}

// Filesize returns the size on the Laravel disk or its override, as in PHP File::getFilesize.
func (f *DiskFile) Filesize(ctx context.Context) (int64, bool, error) {
	info, err := f.disk.Stat(ctx, f.sourcePath)
	if err != nil {
		return 0, false, sourceError("stat disk file", err)
	}
	if f.sizeSet {
		return f.size, true, nil
	}
	return info.Size, true, nil
}

// CanPredictSize reports whether PHP File::fromDisk can supply a size through Stat.
func (f *DiskFile) CanPredictSize(context.Context) bool { return true }

// LastModified returns the override or the Laravel disk modification time.
func (f *DiskFile) LastModified(ctx context.Context) time.Time {
	if !f.modified.IsZero() {
		return f.modified
	}
	if info, err := f.disk.Stat(ctx, f.sourcePath); err == nil {
		return info.LastModified
	}
	return time.Time{}
}

// Open calls ReadStream on the Laravel disk, as in PHP File::getReadableStream.
func (f *DiskFile) Open(ctx context.Context) (io.ReadCloser, error) {
	r, err := f.disk.ReadStream(ctx, f.sourcePath)
	if err != nil {
		return nil, sourceError("open disk file", err)
	}
	return sourceReader{r}, nil
}

// ReaderFile adapts a reader or callback to PHP's FileContract.
type ReaderFile struct {
	fileOptions
	open        func(context.Context) (io.ReadCloser, error)
	seekability seekability
}

type seekability uint8

const (
	seekableUnknown seekability = iota
	seekableNo
	seekableYes
)

func isActuallySeekable(r io.Reader) bool {
	rs, ok := r.(io.ReadSeeker)
	if !ok {
		return false
	}
	_, err := rs.Seek(0, io.SeekCurrent)
	return err == nil
}

// NewReaderFile adapts a Go reader as a one-use PHP FileContract source. The
// caller retains ownership of r, including when it implements io.Closer.
func NewReaderFile(r io.Reader, zipPath string, opts ...SourceOption) (*ReaderFile, error) {
	if isNil(r) {
		return nil, zipstream.ErrFileNotReadable
	}
	seek := seekableNo
	if isActuallySeekable(r) {
		seek = seekableYes
	}
	var mu sync.Mutex
	f, err := NewCallbackFile(func(context.Context) (io.ReadCloser, error) {
		mu.Lock()
		defer mu.Unlock()
		if r == nil {
			return nil, zipstream.ErrFileNotReadable
		}
		reader := r
		r = nil
		if seeker, ok := reader.(io.ReadSeeker); ok {
			return seekReadCloser{ReadSeeker: seeker}, nil
		}
		return io.NopCloser(reader), nil
	}, zipPath, opts...)
	if err != nil {
		return nil, err
	}
	f.seekability = seek
	return f, nil
}

type seekReadCloser struct{ io.ReadSeeker }

func (seekReadCloser) Close() error { return nil }

// NewCallbackFile creates a PHP FileContract source opened lazily by fn.
func NewCallbackFile(fn func(context.Context) (io.ReadCloser, error), zipPath string, opts ...SourceOption) (*ReaderFile, error) {
	if zipPath == "" {
		return nil, ErrFilenameMissing
	}
	if fn == nil {
		return nil, zipstream.ErrFileNotReadable
	}
	return &ReaderFile{fileOptions: sourceOptions("", zipPath, opts), open: fn}, nil
}

// Filesize reports the byte count if set via PHP File::setFilesize's equivalent.
func (f *ReaderFile) Filesize(context.Context) (int64, bool, error) {
	return f.size, f.sizeSet, nil
}

// CanPredictSize reports whether the reader has a known size, like PHP FileContract.
func (f *ReaderFile) CanPredictSize(context.Context) bool { return f.HasKnownFilesize() }

// Open invokes the source callback, as in PHP File::getReadableStream.
func (f *ReaderFile) Open(ctx context.Context) (io.ReadCloser, error) { return f.open(ctx) }

// HTTPFile is PHP HttpFile with opt-in remote access and checked connections.
type HTTPFile struct {
	fileOptions
	client *zipstream.RemoteClient
	mu     sync.Mutex
	probed bool
	length int64
	known  bool
}

// NewHTTPFile creates a PHP HttpFile source using the supplied client policy.
// An empty zipPath uses the basename of the URL path.
func NewHTTPFile(rawURL, zipPath string, client *zipstream.RemoteClient, opts ...SourceOption) (*HTTPFile, error) {
	if client == nil {
		return nil, zipstream.ErrRemoteDisabled
	}
	u, err := client.CheckURL(rawURL)
	if err != nil {
		return nil, err
	}
	if zipPath == "" {
		zipPath = path.Base(u.Path)
		if zipPath == "." || zipPath == "/" {
			return nil, ErrFilenameMissing
		}
	}
	return &HTTPFile{fileOptions: sourceOptions(rawURL, zipPath, opts), client: client}, nil
}

// Filesize probes Content-Length as in PHP HttpFile::calculateFilesize.
func (f *HTTPFile) Filesize(ctx context.Context) (int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sizeSet {
		return f.size, true, nil
	}
	if !f.probed {
		length, known, err := f.client.ProbeSize(ctx, f.key)
		if err != nil {
			return 0, false, err
		}
		f.length, f.known, f.probed = length, known, true
	}
	return f.length, f.known, nil
}

// HasKnownFilesize reports a supplied or probed size, as in PHP File::hasKnownFilesize.
func (f *HTTPFile) HasKnownFilesize() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sizeSet || f.known
}

// CanPredictSize reports whether PHP HttpFile's Content-Length is known.
func (f *HTTPFile) CanPredictSize(ctx context.Context) bool {
	_, known, err := f.Filesize(ctx)
	return err == nil && known
}

// Open fetches the source as in PHP HttpFile::buildReadableStream.
func (f *HTTPFile) Open(ctx context.Context) (io.ReadCloser, error) {
	r, length, known, err := f.client.Open(ctx, f.key)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	probed := !f.sizeSet && f.probed && f.known
	expected := f.length
	f.mu.Unlock()
	if probed {
		if known && length != expected {
			return nil, errors.Join(zipstream.ErrFileSizeIncorrect, r.Close())
		}
		return &exactLengthReader{body: r, expected: expected}, nil
	}
	return r, nil
}

const maxEmptyReads = 16

type exactLengthReader struct {
	body     io.ReadCloser
	expected int64
	read     int64
	probed   bool
	probeErr error
	closed   bool
}

func (e *exactLengthReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if e.read >= e.expected {
		if err := e.checkNoExtra(); err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	rem := e.expected - e.read
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := e.body.Read(p)
	e.read += int64(n)
	if errors.Is(err, io.EOF) {
		e.probed = true
		e.probeErr = nil
		return n, err
	}
	if err != nil {
		return n, err
	}
	if e.read == e.expected {
		if extraErr := e.checkNoExtra(); extraErr != nil {
			return n, extraErr
		}
		return n, io.EOF
	}
	return n, nil
}

func (e *exactLengthReader) checkNoExtra() error {
	if e.probed {
		return e.probeErr
	}
	var probe [1]byte
	for range maxEmptyReads {
		n, err := e.body.Read(probe[:])
		if n > 0 {
			e.probed = true
			e.probeErr = zipstream.ErrFileSizeIncorrect
			return e.probeErr
		}
		if errors.Is(err, io.EOF) {
			e.probed = true
			e.probeErr = nil
			return nil
		}
		if err != nil {
			e.probed = true
			e.probeErr = err
			return err
		}
	}
	e.probed = true
	e.probeErr = io.ErrNoProgress
	return e.probeErr
}

func (e *exactLengthReader) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	var extraErr error
	if e.read == e.expected && !e.probed {
		extraErr = e.checkNoExtra()
	}
	return errors.Join(extraErr, e.body.Close())
}

func sourceSeekability(src Source) seekability {
	switch s := src.(type) {
	case *RawFile, *LocalFile, *DiskFile:
		return seekableYes
	case *HTTPFile:
		return seekableNo
	case *ReaderFile:
		return s.seekability
	default:
		if probe, ok := src.(interface{ Seekable() bool }); ok {
			if probe.Seekable() {
				return seekableYes
			}
			return seekableNo
		}
		return seekableUnknown
	}
}
