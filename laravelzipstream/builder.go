// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	"go.laravel.com/config"
	"go.laravel.com/event"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

type queuedSource struct {
	src       Source
	metaBytes uint64
	rawBytes  uint64
}

// Builder assembles and streams an archive as in PHP STS\ZipStream\Builder.
// Use a builder for one download or write at a time. Fluent methods keep the
// first setup error, which is returned by output methods and Err.
type Builder struct {
	ctx         context.Context
	cfg         Config
	factory     *Factory
	queue       *zipstream.ConflictQueue[queuedSource]
	directories []string
	name        string
	comment     string
	meta        map[string]any
	cache       cacheTarget
	then        func(context.Context, uint64)
	finalSize   uint64
	rawBytes    uint64
	metaBytes   uint64
	err         error
}

// NewBuilder starts a standalone PHP Builder, for example NewBuilder(DefaultConfig(), "reports").
func NewBuilder(cfg Config, name string) *Builder {
	cfg = cfg.clone()
	factory, err := configuredFactory(cfg)
	b := newBuilder(context.Background(), cfg, factory, name)
	return b.fail(err)
}

func newBuilder(ctx context.Context, cfg Config, factory *Factory, name string) *Builder {
	q := zipstream.NewConflictQueue[queuedSource](cfg.ConflictStrategy)
	q.CaseInsensitive = cfg.CaseInsensitiveConflicts
	return &Builder{ctx: ctx, cfg: cfg, factory: factory, queue: q, name: name}
}

func (b *Builder) fail(err error) *Builder {
	if b.err == nil {
		b.err = err
	}
	return b
}

// SetName sets the archive name as in PHP Builder::setName.
func (b *Builder) SetName(name string) *Builder { b.name = name; return b }

// OutputName returns PHP Builder::getOutputName, defaulting to "download.zip".
func (b *Builder) OutputName() string { return zipstream.EnsureZipExtension(b.name) }

// SetComment sets the archive comment as in PHP Builder::setComment.
func (b *Builder) SetComment(comment string) *Builder { b.comment = comment; return b }

// Comment returns PHP Builder::getComment.
func (b *Builder) Comment() string { return b.comment }

// SetMeta sets the builder metadata as in PHP Builder::setMeta.
func (b *Builder) SetMeta(meta map[string]any) *Builder { b.meta = maps.Clone(meta); return b }

// Meta returns a copy of the metadata map as in PHP Builder::getMeta.
func (b *Builder) Meta() map[string]any { return maps.Clone(b.meta) }

// SetCompressionMethod overrides PHP's zipstream.compression_method for this archive.
func (b *Builder) SetCompressionMethod(m zipstream.CompressionMethod) *Builder {
	b.cfg.CompressionMethod = m
	return b
}

// SetPredictSize overrides PHP's zipstream.predict_size for this archive.
func (b *Builder) SetPredictSize(predict bool) *Builder { b.cfg.PredictSize = predict; return b }

// SetASCIIFilenames overrides PHP's zipstream.ascii_filenames for subsequent additions.
func (b *Builder) SetASCIIFilenames(ascii bool) *Builder { b.cfg.ASCIIFilenames = ascii; return b }

// SetConflictStrategy overrides PHP's zipstream.conflict_strategy for subsequent additions.
func (b *Builder) SetConflictStrategy(s zipstream.ConflictStrategy) *Builder {
	if s > zipstream.ConflictRename {
		return b.fail(zipstream.ErrInvalidConfig)
	}
	b.cfg.ConflictStrategy = s
	b.queue.Strategy = s
	return b
}

// SetCaseInsensitiveConflicts applies PHP's zipstream.case_insensitive_conflicts setting.
// Existing entries are reindexed using the new setting and current conflict strategy.
func (b *Builder) SetCaseInsensitiveConflicts(ci bool) *Builder {
	if b.cfg.CaseInsensitiveConflicts == ci || b.err != nil {
		return b
	}
	queue := zipstream.NewConflictQueue[queuedSource](b.cfg.ConflictStrategy)
	queue.CaseInsensitive = ci
	var meta, raw uint64
	for _, dir := range b.directories {
		meta += directoryMetaBytes(dir)
	}
	rawLimit := b.rawLimit()
	for _, e := range b.queue.Entries() {
		resolved, accepted, replaced, err := queue.PlanAdd(e.ZipPath)
		if err != nil {
			return b.fail(err)
		}
		if !accepted {
			continue
		}
		addMeta := entryMetaBytes(resolved, e.Value.src.Comment())
		addRaw := rawSourceBytes(e.Value.src)
		newMeta, newRaw, err := b.nextBudgets(queue.Len(), meta, raw, rawLimit, addMeta, addRaw, replaced)
		if err != nil {
			return b.fail(err)
		}
		name, ok, err := queue.Add(e.ZipPath, queuedSource{src: e.Value.src, metaBytes: addMeta, rawBytes: addRaw})
		if err != nil {
			return b.fail(err)
		}
		if ok {
			e.Value.src.SetZipPath(name)
			meta, raw = newMeta, newRaw
		}
	}
	b.queue = queue
	b.metaBytes = meta
	b.rawBytes = raw
	b.cfg.CaseInsensitiveConflicts = ci
	return b
}

// Add resolves and queues a file as in PHP Builder::add.
func (b *Builder) Add(source string, zipPath ...string) *Builder {
	if b.err != nil {
		return b
	}
	src, err := b.factory.Make(source, optionalPath(zipPath))
	return b.add(src, err)
}

// AddSource queues a PHP FileContract implementation as in Builder::add.
func (b *Builder) AddSource(src Source) *Builder {
	if b.err != nil {
		return b
	}
	if isNil(src) {
		return b.fail(ErrUnsupportedSource)
	}
	name, err := zipstream.NormalizeZipPath(src.ZipPath(), b.cfg.ASCIIFilenames)
	if err != nil {
		return b.fail(err)
	}
	resolved, accepted, replaced, err := b.queue.PlanAdd(name)
	if err != nil {
		return b.fail(err)
	}
	if !accepted {
		return b
	}
	addMeta := entryMetaBytes(resolved, src.Comment())
	addRaw := rawSourceBytes(src)
	newMeta, newRaw, err := b.nextBudgets(b.queue.Len(), b.metaBytes, b.rawBytes, b.rawLimit(), addMeta, addRaw, replaced)
	if err != nil {
		return b.fail(err)
	}
	finalName, ok, err := b.queue.Add(name, queuedSource{src: src, metaBytes: addMeta, rawBytes: addRaw})
	if err != nil {
		return b.fail(err)
	}
	if ok {
		src.SetZipPath(finalName)
		b.metaBytes = newMeta
		b.rawBytes = newRaw
	}
	return b
}

func (b *Builder) add(src Source, err error) *Builder {
	if err != nil {
		return b.fail(err)
	}
	return b.AddSource(src)
}

func optionalPath(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

// AddLocalFile adds a direct filesystem path, as in PHP Builder::add with LocalFile.
func (b *Builder) AddLocalFile(path string, zipPath ...string) *Builder {
	src, err := NewLocalFile(path, optionalPath(zipPath), b.cfg.AllowedRoots)
	return b.add(src, err)
}

// AddFromDisk queues a file on a configured disk as in PHP Builder::addFromDisk.
func (b *Builder) AddFromDisk(diskName, sourcePath string, zipPath ...string) *Builder {
	if b.err != nil {
		return b
	}
	disk, err := namedDisk(b.ctx, diskName)
	if err != nil {
		return b.fail(err)
	}
	src, err := NewDiskFile(disk, diskName, sourcePath, optionalPath(zipPath))
	return b.add(src, err)
}

// AddFromDiskInstance queues a file from a disk instance as in PHP Builder::addFromDisk.
func (b *Builder) AddFromDiskInstance(disk *storage.Disk, sourcePath string, zipPath ...string) *Builder {
	src, err := NewDiskFile(disk, "", sourcePath, optionalPath(zipPath))
	return b.add(src, err)
}

// AddRaw queues bytes as in PHP Builder::addRaw, for example AddRaw(data, "readme.txt").
func (b *Builder) AddRaw(data []byte, zipPath string, opts ...SourceOption) *Builder {
	if b.err != nil {
		return b
	}
	if zipPath == "" {
		return b.fail(ErrFilenameMissing)
	}
	fo := sourceOptions("", zipPath, opts)
	name, err := zipstream.NormalizeZipPath(fo.ZipPath(), b.cfg.ASCIIFilenames)
	if err != nil {
		return b.fail(err)
	}
	resolved, accepted, replaced, err := b.queue.PlanAdd(name)
	if err != nil {
		return b.fail(err)
	}
	if !accepted {
		return b
	}
	addMeta := entryMetaBytes(resolved, fo.Comment())
	addRaw := uint64(len(data))
	// Plan the net charge before cloning data so over-budget payloads are never copied.
	newMeta, newRaw, err := b.nextBudgets(b.queue.Len(), b.metaBytes, b.rawBytes, b.rawLimit(), addMeta, addRaw, replaced)
	if err != nil {
		return b.fail(err)
	}
	src, err := NewRawFile(data, zipPath, opts...)
	if err != nil {
		return b.fail(err)
	}
	finalName, ok, err := b.queue.Add(name, queuedSource{src: src, metaBytes: addMeta, rawBytes: addRaw})
	if err != nil {
		return b.fail(err)
	}
	if ok {
		src.SetZipPath(finalName)
		b.metaBytes = newMeta
		b.rawBytes = newRaw
	}
	return b
}

// AddReader queues a reader as a PHP FileContract source.
func (b *Builder) AddReader(r io.Reader, zipPath string, opts ...SourceOption) *Builder {
	src, err := NewReaderFile(r, zipPath, opts...)
	return b.add(src, err)
}

// AddCallback queues a lazy source as in PHP File::getReadableStream.
func (b *Builder) AddCallback(fn func(context.Context) (io.ReadCloser, error), zipPath string, opts ...SourceOption) *Builder {
	src, err := NewCallbackFile(fn, zipPath, opts...)
	return b.add(src, err)
}

// AddURL queues an HTTP source as in PHP Builder::add with HttpFile, subject to RemotePolicy.
func (b *Builder) AddURL(rawURL string, zipPath ...string) *Builder {
	if b.err != nil {
		return b
	}
	src, err := NewHTTPFile(rawURL, optionalPath(zipPath), b.factory.remote)
	return b.add(src, err)
}

// AddDirectory queues an empty directory as in PHP Builder::addDirectory.
func (b *Builder) AddDirectory(name string) *Builder {
	if b.err != nil {
		return b
	}
	name, err := zipstream.NormalizeZipPath(name, b.cfg.ASCIIFilenames)
	if err != nil {
		return b.fail(err)
	}
	if b.queue.Len()+len(b.directories)+1 > b.cfg.MaxEntries {
		return b.fail(zipstream.ErrLimitExceeded)
	}
	dirBytes := directoryMetaBytes(name)
	if dirBytes > b.cfg.MaxCentralDirectoryBytes || b.metaBytes > b.cfg.MaxCentralDirectoryBytes-dirBytes {
		return b.fail(zipstream.ErrLimitExceeded)
	}
	b.directories = append(b.directories, name)
	b.metaBytes += dirBytes
	return b
}

func (b *Builder) rawLimit() uint64 {
	limit := b.cfg.MaxRawBytes
	if b.cfg.MaxArchiveBytes != 0 && b.cfg.MaxArchiveBytes < limit {
		limit = b.cfg.MaxArchiveBytes
	}
	return limit
}

func directoryMetaBytes(dir string) uint64 {
	extra := len(dir)
	if !strings.HasSuffix(dir, "/") {
		extra++
	}
	return uint64(46 + extra)
}

func entryMetaBytes(name, comment string) uint64 {
	return uint64(46 + len(name) + len(comment))
}

func rawSourceBytes(src Source) uint64 {
	if rf, ok := src.(*RawFile); ok {
		return uint64(len(rf.data))
	}
	return 0
}

func (b *Builder) nextBudgets(
	fileCount int,
	curMeta, curRaw, rawLimit, addMeta, addRaw uint64,
	replaced *zipstream.QueueEntry[queuedSource],
) (uint64, uint64, error) {
	if replaced == nil && fileCount+len(b.directories)+1 > b.cfg.MaxEntries {
		return 0, 0, zipstream.ErrLimitExceeded
	}
	var oldMeta, oldRaw uint64
	if replaced != nil {
		oldMeta = replaced.Value.metaBytes
		oldRaw = replaced.Value.rawBytes
	}
	baseMeta := curMeta - min(curMeta, oldMeta)
	if addMeta > b.cfg.MaxCentralDirectoryBytes || baseMeta > b.cfg.MaxCentralDirectoryBytes-addMeta {
		return 0, 0, zipstream.ErrLimitExceeded
	}
	baseRaw := curRaw - min(curRaw, oldRaw)
	if addRaw > rawLimit || baseRaw > rawLimit-addRaw {
		return 0, 0, zipstream.ErrLimitExceeded
	}
	return baseMeta + addMeta, baseRaw + addRaw, nil
}

// Has reports whether a normalized file path is queued, as in PHP Builder::has.
func (b *Builder) Has(zipPath string) bool {
	name, err := zipstream.NormalizeZipPath(strings.Trim(zipPath, "/"), b.cfg.ASCIIFilenames)
	if err != nil {
		return false
	}
	return b.queue.Has(name)
}

// Files returns the queued sources in archive order as in PHP Builder::getFiles.
func (b *Builder) Files() []Source {
	entries := b.queue.Entries()
	result := make([]Source, 0, len(entries))
	for _, e := range entries {
		result = append(result, e.Value.src)
	}
	return result
}

// Directories returns a copy of PHP Builder::getDirectories.
func (b *Builder) Directories() []string { return slices.Clone(b.directories) }

// HasCache reports whether a cache target has been attached, as in PHP Builder::hasCache.
func (b *Builder) HasCache() bool { return b.cache != nil }

// Then sets the PHP Builder::then callback to run after output succeeds.
func (b *Builder) Then(fn func(ctx context.Context, size uint64)) *Builder { b.then = fn; return b }

// FinalSize returns the size of the last successful archive, as in PHP Builder::getFinalSize.
func (b *Builder) FinalSize() uint64 { return b.finalSize }

// Err returns the first error from configuring or adding to the builder.
func (b *Builder) Err() error { return b.err }

func (b *Builder) context(ctx context.Context) context.Context {
	if ctx == nil {
		return b.ctx
	}
	return ctx
}

// scopedConfig checks whether optional Laravel integrations are available.
// Laravel for Go v0.3.0 exposes Config.From as a panicking scope lookup.
func scopedConfig(ctx context.Context) (cfg *config.Config) {
	defer func() { _ = recover() }()
	return config.From(ctx)
}

func namedDisk(ctx context.Context, name string) (*storage.Disk, error) {
	cfg := scopedConfig(ctx)
	if cfg == nil {
		return nil, ErrUnsupportedDisk
	}
	if name == "" {
		return storage.From(ctx), nil
	}
	if _, ok := cfg.Filesystems.Disks[name]; !ok {
		return nil, ErrUnsupportedDisk
	}
	return storage.From(ctx).Disk(name), nil
}

func dispatch(ctx context.Context, value any) error {
	if scopedConfig(ctx) != nil {
		return event.Dispatch(ctx, value)
	}
	return nil
}

// Response returns a streamed download as in PHP Builder::response.
// Use it from a route, for example return Create(r.Context(), "reports").Response().
func (b *Builder) Response() *web.Response {
	var plan *streamPlan
	res := web.Stream(func(w io.Writer) error {
		_, err := b.stream(plan, w, nil, true)
		return err
	})
	res.Header.Set("Content-Type", "application/x-zip")
	res.Header.Set("Cache-Control", "private, no-store")
	res.Header.Set("Content-Transfer-Encoding", "binary")
	return res.Then(func(r *web.Request, res *web.Response) error {
		keepOpened := r.Method != http.MethodHead
		var err error
		plan, err = b.prepare(r.Context(), false, keepOpened)
		if err != nil {
			return err
		}
		headers, err := zipstream.HTTPHeaders(plan.name, plan.cfg.ContentDisposition, plan.cfg.ContentType)
		if err != nil {
			plan.closeOpened()
			return err
		}
		if keepOpened && plan.hasOpened() {
			plan.setStopAfter(context.AfterFunc(r.Context(), plan.closeOpened))
		}
		if res.Header.Get("Content-Disposition") == "" {
			res.Header.Set("Content-Disposition", headers.Get("Content-Disposition"))
		}
		if plan.predicted && plan.size <= math.MaxInt64 {
			res.Header.Set("Content-Length", strconv.FormatUint(plan.size, 10))
		}
		return nil
	})
}

// WriteTo writes the archive to w, as with PHP Builder's output stream.
func (b *Builder) WriteTo(ctx context.Context, w io.Writer) (uint64, error) {
	if isNil(w) {
		return 0, zipstream.ErrNotWritable
	}
	plan, err := b.prepare(b.context(ctx), false, true)
	if err != nil {
		return 0, err
	}
	defer plan.closeOpened()
	return b.stream(plan, w, nil, false)
}

// CanPredictSize reports whether PHP Builder::canPredictZipSize's conditions hold.
func (b *Builder) CanPredictSize(ctx context.Context) bool {
	if b.err != nil || !b.cfg.PredictSize || b.cfg.CompressionMethod != zipstream.Store {
		return false
	}
	ctx = b.context(ctx)
	for _, e := range b.queue.Entries() {
		if m, set := e.Value.src.CompressionMethod(); set && m != zipstream.Store {
			return false
		}
		if !e.Value.src.CanPredictSize(ctx) {
			return false
		}
	}
	return true
}

// PredictSize calculates the exact archive length without opening payload streams
// (when EnableZeroHeader is false, sources with unknown seekability are probed).
func (b *Builder) PredictSize(ctx context.Context) (uint64, error) {
	plan, err := b.prepare(b.context(ctx), true, false)
	if err != nil {
		return 0, err
	}
	return plan.size, nil
}

type streamEntry struct {
	name   string
	src    Source
	opened io.ReadCloser
	opts   []zipstream.FileOption
	// fallback is used only for preflight when the real length is unknown.
	fallback []zipstream.FileOption
}

type streamPlan struct {
	ctx         context.Context
	cfg         zipstream.Config
	name        string
	meta        map[string]any
	entries     []streamEntry
	directories []string
	predicted   bool
	size        uint64
	mu          sync.Mutex
	stopAfter   func() bool
}

func (p *streamPlan) setStopAfter(stop func() bool) {
	p.mu.Lock()
	p.stopAfter = stop
	p.mu.Unlock()
}

func (p *streamPlan) hasOpened() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.entries {
		if p.entries[i].opened != nil {
			return true
		}
	}
	return false
}

func (p *streamPlan) takeOpened(idx int) io.ReadCloser {
	p.mu.Lock()
	defer p.mu.Unlock()
	rc := p.entries[idx].opened
	p.entries[idx].opened = nil
	return rc
}

func (p *streamPlan) closeOpened() {
	p.mu.Lock()
	stop := p.stopAfter
	p.stopAfter = nil
	var toClose []io.ReadCloser
	for i := range p.entries {
		if p.entries[i].opened != nil {
			toClose = append(toClose, p.entries[i].opened)
			p.entries[i].opened = nil
		}
	}
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	for _, rc := range toClose {
		_ = rc.Close()
	}
}

func (b *Builder) prepare(ctx context.Context, requirePrediction, keepOpened bool) (plan *streamPlan, err error) {
	if b.err != nil {
		return nil, b.err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := b.cfg.core()
	cfg.Comment = b.comment
	// A single timestamp keeps simulation and replay stable even if the clock changes.
	now := cfg.Clock()
	cfg.Clock = func() time.Time { return now }
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	p := &streamPlan{
		ctx: ctx, cfg: cfg, name: b.OutputName(), meta: b.Meta(),
		directories: b.Directories(),
		predicted:   b.cfg.PredictSize && b.cfg.CompressionMethod == zipstream.Store,
	}
	defer func() {
		if err != nil {
			p.closeOpened()
		}
	}()
	predictionRequested := p.predicted || requirePrediction
	for _, e := range b.queue.Entries() {
		file := e.Value.src
		var opened io.ReadCloser
		if !b.cfg.EnableZeroHeader {
			switch sourceSeekability(file) {
			case seekableNo:
				return nil, zipstream.ErrStreamNotSeekable
			case seekableUnknown:
				rc, openErr := file.Open(ctx)
				if openErr != nil {
					return nil, openErr
				}
				if !isActuallySeekable(rc) {
					_ = rc.Close()
					return nil, zipstream.ErrStreamNotSeekable
				}
				if keepOpened {
					opened = rc
				} else {
					_ = rc.Close()
				}
			}
		}
		size, known, err := file.Filesize(ctx)
		if err != nil {
			if opened != nil {
				_ = opened.Close()
			}
			if predictionRequested {
				err = b.predictionFailed(p, 0, err)
			}
			return nil, err
		}
		method, set := file.CompressionMethod()
		if !set {
			method = b.cfg.CompressionMethod
		}
		if method != zipstream.Store && method != zipstream.Deflate || known && size < 0 {
			if opened != nil {
				_ = opened.Close()
			}
			return nil, zipstream.ErrInvalidConfig
		}
		canPredict := p.predicted && known && method == zipstream.Store && file.CanPredictSize(ctx)
		p.predicted = canPredict
		options := []zipstream.FileOption{
			zipstream.FileComment(file.Comment()), zipstream.LastModified(file.LastModified(ctx)),
		}
		// Treat unknown compressed lengths as empty for structural preflight.
		forecastSize := int64(0)
		if known && method == zipstream.Store {
			forecastSize = size
		}
		fallback := append(slices.Clone(options), zipstream.FileCompressionMethod(zipstream.Store), zipstream.ExactSize(forecastSize))
		options = append(options, zipstream.FileCompressionMethod(method))
		if known {
			options = append(options, zipstream.ExactSize(size))
		}
		p.entries = append(p.entries, streamEntry{name: e.ZipPath, src: file, opened: opened, opts: options, fallback: fallback})
	}
	if requirePrediction && !p.predicted {
		return nil, b.predictionFailed(p, 0, zipstream.ErrSimulationFileUnknown)
	}
	// Strict simulation validates metadata and limits without reading payloads.
	// When any length is unknown, the result is only a lower bound.
	size, err := p.archive(io.Discard, zipstream.ModeSimulateStrict, false)
	if err != nil {
		if predictionRequested {
			err = b.predictionFailed(p, 0, err)
		}
		return nil, err
	}
	if p.predicted {
		p.size = size
	}
	return p, nil
}

func (p *streamPlan) archive(w io.Writer, mode zipstream.OperationMode, flush bool) (uint64, error) {
	cfg := p.cfg
	cfg.OperationMode, cfg.FlushOutput = mode, flush
	archive, err := zipstream.New(w, zipstream.WithConfig(cfg))
	if err != nil {
		return 0, err
	}
	for i, entry := range p.entries {
		opts := entry.opts
		if mode == zipstream.ModeSimulateStrict && !p.predicted {
			opts = entry.fallback
		}
		err := archive.AddFileFromCallback(entry.name, func() (io.ReadCloser, error) {
			if err := p.ctx.Err(); err != nil {
				return nil, err
			}
			if mode == zipstream.ModeNormal {
				if rc := p.takeOpened(i); rc != nil {
					return rc, nil
				}
			}
			return entry.src.Open(p.ctx)
		}, opts...)
		if err != nil {
			return 0, err
		}
	}
	for _, dir := range p.directories {
		if err := archive.AddDirectory(dir); err != nil {
			return 0, err
		}
	}
	return archive.Finish()
}

func (b *Builder) predictionFailed(p *streamPlan, actual uint64, err error) error {
	return errors.Join(err, dispatch(p.ctx, ZipSizePredictionFailed{
		OutputName: p.name, Expected: p.size, Actual: actual, Err: err,
	}))
}
