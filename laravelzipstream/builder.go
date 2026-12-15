// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	"go.laravel.com/config"
	"go.laravel.com/event"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

// Builder assembles and streams an archive as in PHP STS\ZipStream\Builder.
// Use a builder for one download or write at a time. Fluent methods keep the
// first setup error, which is returned by output methods and Err.
type Builder struct {
	ctx         context.Context
	cfg         Config
	factory     *Factory
	queue       *zipstream.ConflictQueue[Source]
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
	q := zipstream.NewConflictQueue[Source](cfg.ConflictStrategy)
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
	queue := zipstream.NewConflictQueue[Source](b.cfg.ConflictStrategy)
	queue.CaseInsensitive = ci
	for _, e := range b.queue.Entries() {
		name, accepted, err := queue.Add(e.ZipPath, e.Value)
		if err != nil {
			return b.fail(err)
		}
		if accepted {
			e.Value.SetZipPath(name)
		}
	}
	b.queue = queue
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
	if err := b.checkQueueBudget(name, src.Comment()); err != nil {
		return b.fail(err)
	}
	name, accepted, err := b.queue.Add(name, src)
	if err != nil {
		return b.fail(err)
	}
	if accepted {
		src.SetZipPath(name)
		b.recomputeBudgets()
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
	limit := b.cfg.MaxRawBytes
	if b.cfg.MaxArchiveBytes != 0 && b.cfg.MaxArchiveBytes < limit {
		limit = b.cfg.MaxArchiveBytes
	}
	n := uint64(len(data))
	if n > limit || b.rawBytes > limit-n {
		return b.fail(zipstream.ErrLimitExceeded)
	}
	src, err := NewRawFile(data, zipPath, opts...)
	if err != nil {
		return b.fail(err)
	}
	return b.AddSource(src)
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
	dirName := name
	if !strings.HasSuffix(dirName, "/") {
		dirName += "/"
	}
	if err := b.checkQueueBudget(dirName, ""); err != nil {
		return b.fail(err)
	}
	b.directories = append(b.directories, name)
	b.recomputeBudgets()
	return b
}

func (b *Builder) checkQueueBudget(name, comment string) error {
	addsEntry := !b.queue.Has(name) || b.cfg.ConflictStrategy == zipstream.ConflictRename
	if addsEntry && len(b.queue.Entries())+len(b.directories)+1 > b.cfg.MaxEntries {
		return zipstream.ErrLimitExceeded
	}
	entryBytes := uint64(46 + len(name) + len(comment))
	if entryBytes > b.cfg.MaxCentralDirectoryBytes || (addsEntry && b.metaBytes > b.cfg.MaxCentralDirectoryBytes-entryBytes) {
		return zipstream.ErrLimitExceeded
	}
	return nil
}

func (b *Builder) recomputeBudgets() {
	var meta, raw uint64
	for _, e := range b.queue.Entries() {
		meta += uint64(46 + len(e.ZipPath) + len(e.Value.Comment()))
		if rf, ok := e.Value.(*RawFile); ok {
			raw += uint64(len(rf.data))
		}
	}
	for _, dir := range b.directories {
		extra := len(dir)
		if !strings.HasSuffix(dir, "/") {
			extra++
		}
		meta += uint64(46 + extra)
	}
	b.metaBytes = meta
	b.rawBytes = raw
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
		result = append(result, e.Value)
	}
	return result
}

// Directories returns a copy of PHP Builder::getDirectories.
func (b *Builder) Directories() []string { return slices.Clone(b.directories) }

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
	return web.Stream(func(w io.Writer) error {
		_, err := b.stream(plan, w, nil, true)
		return err
	}).Then(func(r *web.Request, res *web.Response) error {
		var err error
		plan, err = b.prepare(r.Context(), false)
		if err != nil {
			return err
		}
		headers, err := zipstream.HTTPHeaders(plan.name, plan.cfg.ContentDisposition, plan.cfg.ContentType)
		if err != nil {
			return err
		}
		for name, values := range headers {
			res.Header[name] = values
		}
		if plan.predicted {
			res.Header.Set("Content-Length", strconv.FormatUint(plan.size, 10))
		}
		res.Header.Set("X-Accel-Buffering", "no")
		return nil
	})
}

// WriteTo writes the archive to w, as with PHP Builder's output stream.
func (b *Builder) WriteTo(ctx context.Context, w io.Writer) (uint64, error) {
	if isNil(w) {
		return 0, zipstream.ErrNotWritable
	}
	plan, err := b.prepare(b.context(ctx), false)
	if err != nil {
		return 0, err
	}
	return b.stream(plan, w, nil, false)
}

// CanPredictSize reports whether PHP Builder::canPredictZipSize's conditions hold.
func (b *Builder) CanPredictSize(ctx context.Context) bool {
	if b.err != nil || !b.cfg.PredictSize || b.cfg.CompressionMethod != zipstream.Store {
		return false
	}
	ctx = b.context(ctx)
	for _, e := range b.queue.Entries() {
		if m, set := e.Value.CompressionMethod(); set && m != zipstream.Store {
			return false
		}
		if !e.Value.CanPredictSize(ctx) {
			return false
		}
	}
	return true
}

// PredictSize calculates the exact archive length without opening payload streams.
func (b *Builder) PredictSize(ctx context.Context) (uint64, error) {
	plan, err := b.prepare(b.context(ctx), true)
	if err != nil {
		return 0, err
	}
	return plan.size, nil
}

type streamEntry struct {
	name string
	src  Source
	opts []zipstream.FileOption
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
}

func (b *Builder) prepare(ctx context.Context, requirePrediction bool) (*streamPlan, error) {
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
	predictionRequested := p.predicted || requirePrediction
	for _, e := range b.queue.Entries() {
		file := e.Value
		size, known, err := file.Filesize(ctx)
		if err != nil {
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
		p.entries = append(p.entries, streamEntry{name: e.ZipPath, src: file, opts: options, fallback: fallback})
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
	for _, entry := range p.entries {
		opts := entry.opts
		if mode == zipstream.ModeSimulateStrict && !p.predicted {
			opts = entry.fallback
		}
		err := archive.AddFileFromCallback(entry.name, func() (io.ReadCloser, error) {
			if err := p.ctx.Err(); err != nil {
				return nil, err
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
