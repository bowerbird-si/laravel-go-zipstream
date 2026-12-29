// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	"go.laravel.com/storage"
)

type cacheTarget func(context.Context) (io.WriteCloser, error)

// Cache sets a lazy local cache as in PHP Builder::cache. The destination
// appears after the complete archive has been written.
func (b *Builder) Cache(filePath string) *Builder {
	b.cache = func(context.Context) (io.WriteCloser, error) {
		return zipstream.CreateAtomicFileWithParents(filePath, b.cfg.AllowedRoots)
	}
	return b
}

// CacheToDisk sets a lazy storage cache as in PHP Builder::cacheToDisk.
func (b *Builder) CacheToDisk(diskName, filePath string) *Builder {
	b.cache = func(ctx context.Context) (io.WriteCloser, error) {
		disk, err := namedDisk(ctx, diskName)
		if err != nil {
			return nil, err
		}
		return newDiskOutput(ctx, disk, filePath), nil
	}
	return b
}

// CacheToDiskInstance sets a PHP Builder::cacheToDisk target using a disk instance.
func (b *Builder) CacheToDiskInstance(disk *storage.Disk, filePath string) *Builder {
	if disk == nil {
		return b.fail(ErrUnsupportedDisk)
	}
	b.cache = func(ctx context.Context) (io.WriteCloser, error) {
		return newDiskOutput(ctx, disk, filePath), nil
	}
	return b
}

// CacheWriter supplies a writer for PHP Builder::cache. The writer is closed
// after streaming, including on failure. Implement Abort to discard partial output.
func (b *Builder) CacheWriter(w io.WriteCloser) *Builder {
	if isNil(w) {
		return b.fail(zipstream.ErrNotWritable)
	}
	b.cache = func(context.Context) (io.WriteCloser, error) { return w, nil }
	return b
}

// SaveTo writes the archive to dirPath as in PHP Builder::saveTo.
func (b *Builder) SaveTo(ctx context.Context, dirPath string) (uint64, error) {
	plan, err := b.prepare(b.context(ctx), false, true)
	if err != nil {
		return 0, err
	}
	defer plan.closeOpened()
	name, err := outputBasename(plan.name)
	if err != nil {
		return 0, err
	}
	target := name
	if dirPath != "" {
		target = strings.TrimSuffix(dirPath, string(filepath.Separator)) + string(filepath.Separator) + name
	}
	dst, err := zipstream.CreateAtomicFileWithParents(target, b.cfg.AllowedRoots)
	if err != nil {
		return 0, err
	}
	return b.stream(plan, dst, dst, false)
}

// SaveToDisk saves the archive to a named disk, as in PHP Builder::saveToDisk.
func (b *Builder) SaveToDisk(ctx context.Context, diskName, dirPath string) (uint64, error) {
	ctx = b.context(ctx)
	disk, err := namedDisk(ctx, diskName)
	if err != nil {
		return 0, err
	}
	return b.SaveToDiskInstance(ctx, disk, dirPath)
}

// SaveToDiskInstance saves the archive to a disk instance, as in PHP Builder::saveToDisk.
func (b *Builder) SaveToDiskInstance(ctx context.Context, disk *storage.Disk, dirPath string) (uint64, error) {
	if disk == nil {
		return 0, ErrUnsupportedDisk
	}
	plan, err := b.prepare(b.context(ctx), false, true)
	if err != nil {
		return 0, err
	}
	defer plan.closeOpened()
	name, err := outputBasename(plan.name)
	if err != nil {
		return 0, err
	}
	// Pass the directory through to storage's path validator without cleaning it.
	target := name
	if dirPath != "" {
		target = strings.TrimSuffix(dirPath, "/") + "/" + name
	}
	dst := newDiskOutput(plan.ctx, disk, target)
	return b.stream(plan, dst, dst, false)
}

func outputBasename(name string) (string, error) {
	if strings.ContainsAny(name, "/\\") || path.Base(name) != name {
		return "", zipstream.ErrInvalidFileName
	}
	stem := strings.TrimSuffix(name, ".zip")
	if stem != "" && (strings.HasSuffix(stem, ".") || strings.HasSuffix(stem, " ")) {
		return "", zipstream.ErrInvalidFileName
	}
	return zipstream.FilterFilename(name)
}

type abortableOutput interface {
	io.WriteCloser
	Abort() error
}

type diskOutput struct {
	*io.PipeWriter
	done chan error
}

func newDiskOutput(ctx context.Context, disk *storage.Disk, filePath string) *diskOutput {
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := disk.WriteStream(ctx, filePath, r)
		if err != nil {
			err = &zipstream.Error{Op: "write disk file", Kind: zipstream.ErrNotWritable, Err: err}
		}
		_ = r.CloseWithError(err)
		done <- err
	}()
	return &diskOutput{PipeWriter: w, done: done}
}

func (d *diskOutput) Close() error {
	_ = d.PipeWriter.Close()
	return <-d.done
}

func (d *diskOutput) Abort() error {
	_ = d.PipeWriter.CloseWithError(os.ErrClosed)
	err := <-d.done
	if errors.Is(err, os.ErrClosed) {
		return nil
	}
	return err
}

func (b *Builder) stream(p *streamPlan, w io.Writer, dst abortableOutput, flush bool) (size uint64, err error) {
	defer p.closeOpened()
	if dst != nil {
		defer func() {
			if dst != nil {
				err = errors.Join(err, dst.Abort())
			}
		}()
	}
	if err := dispatch(p.ctx, ZipStreaming{
		OutputName: p.name, PredictedSize: p.size, HasPredictedSize: p.predicted,
		Meta: p.meta, FileCount: len(p.entries),
	}); err != nil {
		return 0, err
	}
	var cache io.WriteCloser
	if b.cache != nil {
		cache, err = b.cache(p.ctx)
		if err != nil {
			return 0, err
		}
	}
	tee := zipstream.NewTeeOutput(w, cache)
	defer func() {
		_ = tee.Abort()
	}()
	size, err = p.archive(tee, zipstream.ModeNormal, flush)
	if p.predicted && (err == nil && size != p.size || errors.Is(err, zipstream.ErrFileSizeIncorrect)) {
		err = b.predictionFailed(p, tee.BytesWritten(), errors.Join(zipstream.ErrFileSizeIncorrect, err))
	}
	if err != nil {
		return 0, err
	}
	if err = tee.Close(); err != nil {
		return 0, err
	}
	if dst != nil {
		err = dst.Close()
		dst = nil
		if err != nil {
			return 0, err
		}
	}
	b.finalSize = size
	err = dispatch(p.ctx, ZipStreamed{OutputName: p.name, Size: size, Meta: b.Meta(), FileCount: len(p.entries)})
	if b.then != nil {
		b.then(p.ctx, size)
	}
	return size, err
}
