// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import (
	"bytes"
	"compress/flate"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Stream writes a ZIP archive to an io.Writer, like ZipStream\ZipStream.
// Use one goroutine per Stream. A write failure or incomplete entry ends the archive.
type Stream struct {
	output  io.Writer
	config  Config
	headers http.Header
	buffer  []byte

	offset          uint64
	central         [][]byte
	centralSize     uint64
	entries         int
	finished        bool
	simulationReady bool
	replaying       bool
	prediction      uint64
	recording       []simulationEntry
}

type input struct {
	io.Reader
	close func() error
}

type entry struct {
	header    entryHeader
	options   fileOptions
	source    func() (input, error)
	knownSize *int64
	// A caller-owned reader needs a rewind if lax simulation consumes it.
	borrowed io.Reader
}

type simulationEntry struct {
	entry entry
	size  uint64
}

// New creates a streaming archive as in ZipStream\ZipStream::__construct.
// For example, New(w, WithDefaultCompressionMethod(Store)) writes uncompressed entries.
func New(w io.Writer, opts ...Option) (*Stream, error) {
	if w == nil {
		return nil, failure("new stream", ErrNotWritable, "nil writer", nil)
	}
	c := DefaultConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	headers, err := HTTPHeaders(c.OutputName, c.ContentDisposition, c.ContentType)
	if err != nil {
		return nil, err
	}
	return &Stream{output: w, config: c, headers: headers}, nil
}

// HTTPHeaders returns a copy of the response headers from ZipStream\ZipStream::sendHttpHeaders.
func (s *Stream) HTTPHeaders() (http.Header, error) { return s.headers.Clone(), nil }

// AddFile adds bytes as in ZipStream\ZipStream::addFile.
// When simulating, keep data unchanged until ExecuteSimulation returns.
func (s *Stream) AddFile(fileName string, data []byte, opts ...FileOption) error {
	e, err := s.prepareEntry(fileName, opts)
	if err != nil {
		return err
	}
	size := int64(len(data))
	e.knownSize = &size
	e.source = func() (input, error) { return input{Reader: bytes.NewReader(data)}, nil }
	return s.add(e, input{})
}

// AddFileFromPath opens and adds a regular file as in ZipStream\ZipStream::addFileFromPath.
// For simulation keep the path and its contents stable until execution.
func (s *Stream) AddFileFromPath(fileName, path string, opts ...FileOption) error {
	e, err := s.prepareEntry(fileName, opts)
	if err != nil {
		return err
	}
	f, info, err := openRegularFile(path)
	if err != nil {
		return err
	}
	defer f.Close()
	size := info.Size()
	e.knownSize = &size
	if e.options.modified.IsZero() {
		e.options.modified = info.ModTime()
	}
	e.source = func() (input, error) {
		f, _, err := openRegularFile(path)
		if err != nil {
			return input{}, err
		}
		return input{Reader: f, close: f.Close}, nil
	}
	return s.add(e, input{Reader: f})
}

// AddFileFromReader adds a caller-owned reader, like ZipStream\ZipStream::addFileFromStream.
// Lax simulation requires a seekable reader when it has to read the payload.
func (s *Stream) AddFileFromReader(fileName string, r io.Reader, opts ...FileOption) error {
	e, err := s.prepareEntry(fileName, opts)
	if err != nil {
		return err
	}
	if r == nil {
		return failure("add reader", ErrFileNotReadable, "nil reader", nil)
	}
	e.borrowed = r
	e.source = func() (input, error) { return input{Reader: r}, nil }
	return s.add(e, input{})
}

// AddFileFromCallback adds a lazily opened source as in ZipStream\ZipStream::addFileFromCallback.
// The stream closes each returned reader. For replay, fn must open a fresh source.
func (s *Stream) AddFileFromCallback(fileName string, fn func() (io.ReadCloser, error), opts ...FileOption) error {
	e, err := s.prepareEntry(fileName, opts)
	if err != nil {
		return err
	}
	if fn == nil {
		return failure("add callback", ErrFileNotReadable, "nil callback", nil)
	}
	e.source = func() (input, error) {
		r, err := fn()
		if err != nil {
			if r != nil {
				err = errors.Join(err, r.Close())
			}
			return input{}, failure("open callback source", ErrFileNotReadable, "", err)
		}
		if r == nil {
			return input{}, failure("open callback source", ErrFileNotReadable, "nil reader", nil)
		}
		return input{Reader: r, close: r.Close}, nil
	}
	return s.add(e, input{})
}

// AddDirectory writes an empty directory as in ZipStream\ZipStream::addDirectory.
// For example, "docs" is added as "docs/".
func (s *Stream) AddDirectory(fileName string, opts ...FileOption) error {
	opts = append(append([]FileOption(nil), opts...), FileCompressionMethod(Store), ExactSize(0), MaxSize(0), ZeroHeader(false))
	if !strings.HasSuffix(fileName, "/") {
		fileName += "/"
	}
	return s.AddFile(fileName, nil, opts...)
}

func (s *Stream) prepareEntry(fileName string, opts []FileOption) (entry, error) {
	if s.finished || s.simulationReady {
		return entry{}, failure("add entry", ErrArchiveFinished, "", nil)
	}
	if s.entries >= s.config.MaxEntries {
		return entry{}, failure("add entry", ErrLimitExceeded, "entry count", nil)
	}
	if !s.config.EnableZip64 && s.entries >= max16-1 {
		return entry{}, failure("add entry", ErrOverflow, "entry count requires ZIP64", nil)
	}
	name, err := FilterFilename(fileName)
	if err != nil {
		return entry{}, err
	}
	o := fileOptions{
		method:     s.config.DefaultCompressionMethod,
		level:      s.config.DefaultDeflateLevel,
		zeroHeader: s.config.DefaultEnableZeroHeader,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if !validMethod(o.method) || !validLevel(o.level) || len(o.comment) > max16 ||
		o.maxSize != nil && *o.maxSize < 0 || o.exactSize != nil && *o.exactSize < 0 {
		return entry{}, failure("add entry", ErrInvalidConfig, "invalid file options", nil)
	}
	if o.maxSize != nil && o.exactSize != nil && *o.exactSize > *o.maxSize {
		return entry{}, failure("add entry", ErrFileSizeIncorrect, "exact size exceeds maximum size", nil)
	}
	if err := s.checkCentralSize(uint64(centralHeaderSize + len(name) + len(o.comment))); err != nil {
		return entry{}, err
	}
	version := VersionStore
	if o.method == Deflate {
		version = VersionDeflate
	}
	h := entryHeader{name: name, comment: o.comment, method: o.method, version: version}
	if o.zeroHeader {
		h.flags |= BitZeroHeader
	}
	if utf8.ValidString(name) && utf8.ValidString(o.comment) {
		h.flags |= BitEFS
	}
	return entry{header: h, options: o}, nil
}

func (s *Stream) checkCentralSize(size uint64) error {
	if size > s.config.MaxCentralDirectoryBytes-s.centralSize {
		return failure("add entry", ErrLimitExceeded, "central directory bytes", nil)
	}
	return nil
}

func (e entry) readLimit() uint64 {
	limit := uint64(math.MaxUint64)
	if e.options.maxSize != nil {
		limit = uint64(*e.options.maxSize)
	}
	if e.options.exactSize != nil {
		limit = min(limit, uint64(*e.options.exactSize))
	}
	return limit
}

func (e entry) forecast() (uint64, bool) {
	if e.options.method != Store {
		return 0, false
	}
	if e.options.exactSize != nil {
		return uint64(*e.options.exactSize), true
	}
	if e.knownSize != nil {
		return min(uint64(*e.knownSize), e.readLimit()), true
	}
	return 0, false
}

func (s *Stream) add(e entry, opened input) error {
	e.header.offset = s.offset
	if e.options.modified.IsZero() {
		e.options.modified = s.config.Clock()
	}
	stamp, err := DateTimeToDOSTime(e.options.modified)
	if err != nil {
		return err
	}
	e.header.dosTime = stamp
	cd, err := s.process(e, opened)
	if err != nil {
		if s.config.OperationMode != ModeNormal {
			s.offset = e.header.offset
		} else if s.offset != e.header.offset {
			s.fail()
		}
		return err
	}
	s.entries++
	s.centralSize += uint64(len(cd))
	if s.config.OperationMode == ModeNormal {
		s.central = append(s.central, cd)
	} else {
		// Freeze forecasted prefixes so larger replacement sources cannot alter replay length.
		if size, ok := e.forecast(); ok {
			n := int64(size)
			e.options.exactSize = &n
		}
		s.recording = append(s.recording, simulationEntry{entry: e, size: s.offset - e.header.offset})
	}
	return nil
}

func (s *Stream) process(e entry, in input) (cd zipRecord, err error) {
	simulating := s.config.OperationMode != ModeNormal
	forecast, known := e.forecast()
	if s.config.OperationMode == ModeSimulateStrict && !known {
		return nil, failure("simulate entry", ErrSimulationFileUnknown, "", nil)
	}
	if simulating && known {
		stats := fileStats{uncompressed: forecast, compressed: forecast}
		return s.writeEntry(e, stats, nil)
	}

	if in.Reader == nil {
		in, err = e.source()
		if err != nil {
			return nil, err
		}
	}
	if in.close != nil {
		defer func() {
			if closeErr := in.close(); err == nil && closeErr != nil {
				if errors.Is(closeErr, ErrFileSizeIncorrect) {
					err = failure("close entry source", ErrFileSizeIncorrect, "", closeErr)
				} else {
					err = failure("close entry source", ErrFileNotReadable, "", closeErr)
				}
			}
		}()
	}

	var rewind func() error
	if !e.options.zeroHeader || simulating && e.borrowed != nil {
		rewind, err = rewindReader(in.Reader)
		if err != nil {
			return nil, err
		}
	}
	var stats fileStats
	if simulating || !e.options.zeroHeader {
		stats, err = s.readPayload(e, in, io.Discard)
		if rewind != nil {
			rewindErr := rewind()
			if err == nil {
				err = rewindErr
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if simulating {
		return s.writeEntry(e, stats, nil)
	}
	return s.writeEntry(e, stats, in)
}

func rewindReader(r io.Reader) (func() error, error) {
	seeker, ok := r.(io.Seeker)
	if !ok {
		return nil, failure("rewind entry", ErrStreamNotSeekable, "", nil)
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, failure("tell entry position", ErrStreamNotSeekable, "", err)
	}
	return func() error {
		pos, err := seeker.Seek(start, io.SeekStart)
		if err != nil || pos != start {
			return failure("rewind entry", ErrStreamNotSeekable, "", err)
		}
		return nil
	}, nil
}

func (s *Stream) writeEntry(e entry, stats fileStats, r io.Reader) (zipRecord, error) {
	h := e.header
	localStats := stats
	if e.options.zeroHeader {
		localStats = fileStats{}
	}
	local, err := h.local(localStats, s.config.EnableZip64)
	if err != nil {
		return nil, err
	}
	if r == nil || !e.options.zeroHeader {
		if stats.compressed > math.MaxUint64-uint64(len(local)) {
			return nil, failure("write entry", ErrOverflow, "", nil)
		}
		if err := s.checkAdvance(uint64(len(local)) + stats.compressed); err != nil {
			return nil, err
		}
	}
	if err := s.write(local); err != nil {
		return nil, err
	}
	if r == nil {
		if err := s.advance(stats.compressed); err != nil {
			return nil, err
		}
	} else {
		actual, err := s.readPayload(e, r, streamWriter{s})
		if err != nil {
			return nil, err
		}
		if !e.options.zeroHeader && actual != stats {
			return nil, failure("write entry", ErrFileSizeIncorrect, "source changed between header and output passes", nil)
		}
		stats = actual
	}
	cd, err := h.central(stats)
	if err != nil {
		return nil, err
	}
	if err := s.checkCentralSize(uint64(len(cd))); err != nil {
		return nil, err
	}
	if err := s.write(h.descriptor(stats)); err != nil {
		return nil, err
	}
	return cd, nil
}

type streamWriter struct{ s *Stream }

func (w streamWriter) Write(p []byte) (int, error) {
	if err := w.s.write(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

type payloadCounter struct {
	io.Writer
	n     uint64
	check func(uint64) error
}

func (w *payloadCounter) Write(p []byte) (int, error) {
	if uint64(len(p)) > math.MaxUint64-w.n {
		return 0, failure("write payload", ErrOverflow, "", nil)
	}
	if w.check != nil {
		if err := w.check(w.n + uint64(len(p))); err != nil {
			return 0, err
		}
	}
	n, err := w.Writer.Write(p)
	w.n += uint64(n)
	return n, err
}

func (s *Stream) readPayload(e entry, r io.Reader, out io.Writer) (fileStats, error) {
	compressed := &payloadCounter{Writer: out}
	if out == io.Discard {
		compressed.check = s.checkAdvance
	}
	var dst io.Writer = compressed
	var deflater *flate.Writer
	if e.options.method == Deflate {
		var err error
		deflater, err = flate.NewWriter(dst, e.options.level)
		if err != nil {
			return fileStats{}, failure("compress entry", ErrInvalidConfig, "", err)
		}
		dst = deflater
	}
	if s.buffer == nil {
		s.buffer = make([]byte, s.config.ChunkSize)
	}
	var stats fileStats
	limit := e.readLimit()
	emptyReads := 0
	for stats.uncompressed < limit {
		buf := s.buffer[:min(limit-stats.uncompressed, uint64(len(s.buffer)))]
		n, readErr := r.Read(buf)
		if n < 0 || n > len(buf) {
			return fileStats{}, failure("read entry", ErrFileNotReadable, "invalid read count", nil)
		}
		if n > 0 {
			emptyReads = 0
			stats.uncompressed += uint64(n)
			if !s.config.EnableZip64 && stats.uncompressed >= max32 {
				return fileStats{}, failure("read entry", ErrOverflow, "uncompressed size requires ZIP64", nil)
			}
			stats.crc = crc32.Update(stats.crc, crc32.IEEETable, buf[:n])
			if _, err := dst.Write(buf[:n]); err != nil {
				return fileStats{}, err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if errors.Is(readErr, ErrFileSizeIncorrect) {
				return fileStats{}, failure("read entry", ErrFileSizeIncorrect, "", readErr)
			}
			return fileStats{}, failure("read entry", ErrFileNotReadable, "", readErr)
		}
		if n == 0 {
			emptyReads++
			if emptyReads == 100 {
				return fileStats{}, failure("read entry", ErrFileNotReadable, "", io.ErrNoProgress)
			}
		}
	}
	if e.options.exactSize != nil && stats.uncompressed != uint64(*e.options.exactSize) {
		return fileStats{}, failure("read entry", ErrFileSizeIncorrect, "source ended before exact size", nil)
	}
	if deflater != nil {
		if err := deflater.Close(); err != nil {
			return fileStats{}, err
		}
	}
	stats.compressed = compressed.n
	return stats, nil
}

func (s *Stream) checkAdvance(n uint64) error {
	if n > math.MaxUint64-s.offset || !s.config.EnableZip64 && s.offset+n >= max32 {
		return failure("write archive", ErrOverflow, "archive byte count", nil)
	}
	if s.config.MaxArchiveBytes != 0 && s.offset+n > s.config.MaxArchiveBytes {
		return failure("write archive", ErrLimitExceeded, "archive byte count", nil)
	}
	if s.replaying && s.offset+n > s.prediction {
		return failure("replay archive", ErrFileSizeIncorrect, "archive exceeds predicted size", nil)
	}
	return nil
}

func (s *Stream) advance(n uint64) error {
	if err := s.checkAdvance(n); err != nil {
		return err
	}
	s.offset += n
	return nil
}

func (s *Stream) write(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	if err := s.checkAdvance(uint64(len(p))); err != nil {
		return err
	}
	if s.config.OperationMode == ModeNormal {
		if s.config.SendHTTPHeaders && s.config.HTTPHeaderCallback != nil {
			for _, name := range []string{"Content-Type", "Content-Disposition", "Cache-Control", "Content-Transfer-Encoding"} {
				s.config.HTTPHeaderCallback(name, s.headers.Get(name))
			}
			s.config.SendHTTPHeaders = false
		}
		n, err := s.output.Write(p)
		if err == nil && n != len(p) {
			err = io.ErrShortWrite
		}
		if err == nil && s.config.FlushOutput {
			err = flushWriter(s.output)
		}
		if err != nil {
			s.fail()
			return failure("write archive", ErrNotWritable, "", err)
		}
	}
	s.offset += uint64(len(p))
	return nil
}

func (s *Stream) fail() {
	if !s.finished {
		if output, ok := s.output.(interface{ Abort() error }); ok {
			_ = output.Abort()
		}
	}
	s.finished = true
	s.central = nil
	s.recording = nil
	s.buffer = nil
}

// Finish writes the central directory and returns the total archive size, like
// ZipStream\ZipStream::finish. In simulation it finalizes the size forecast.
func (s *Stream) Finish() (uint64, error) {
	if s.finished || s.simulationReady {
		return 0, failure("finish archive", ErrArchiveFinished, "", nil)
	}
	end, err := endRecords(uint64(s.entries), s.offset, s.centralSize, s.config.Comment, s.config.EnableZip64)
	if err == nil {
		if s.centralSize > math.MaxUint64-uint64(len(end)) {
			err = failure("finish archive", ErrOverflow, "", nil)
		} else {
			err = s.checkAdvance(s.centralSize + uint64(len(end)))
		}
	}
	if err != nil {
		if s.config.OperationMode == ModeNormal {
			s.fail()
		}
		return 0, err
	}
	if s.config.OperationMode != ModeNormal {
		s.prediction = s.offset + s.centralSize + uint64(len(end))
		s.offset, s.centralSize, s.entries = 0, 0, 0
		s.config.OperationMode = ModeNormal
		s.simulationReady = true
		return s.prediction, nil
	}
	if s.replaying && s.offset+s.centralSize+uint64(len(end)) != s.prediction {
		s.fail()
		return 0, failure("replay archive", ErrFileSizeIncorrect, "archive size changed since simulation", nil)
	}
	for _, record := range s.central {
		if err := s.write(record); err != nil {
			return 0, err
		}
	}
	if err := s.write(end); err != nil {
		return 0, err
	}
	s.central, s.recording, s.buffer = nil, nil, nil
	s.finished = true
	return s.offset, nil
}

// ExecuteSimulation writes a finalized simulation as in ZipStream\ZipStream::executeSimulation.
func (s *Stream) ExecuteSimulation() (uint64, error) {
	if s.finished {
		return 0, failure("execute simulation", ErrArchiveFinished, "", nil)
	}
	if !s.simulationReady {
		return 0, failure("execute simulation", ErrSimulationNotFinished, "", nil)
	}
	s.simulationReady = false
	s.replaying = true
	for _, plan := range s.recording {
		e := plan.entry
		cd, err := s.process(e, input{})
		if err == nil && s.offset-e.header.offset != plan.size {
			err = failure("execute simulation", ErrFileSizeIncorrect, "entry size changed since simulation", nil)
		}
		if err != nil {
			s.fail()
			return 0, err
		}
		s.entries++
		s.central = append(s.central, cd)
		s.centralSize += uint64(len(cd))
	}
	return s.Finish()
}
