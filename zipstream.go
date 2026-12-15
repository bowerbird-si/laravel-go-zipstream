// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import "time"

// Version is the version of this module.
const Version = "0.1.0"

// FileOption sets a per-entry option of ZipStream\ZipStream::addFile.
type FileOption func(*fileOptions)

type fileOptions struct {
	method             CompressionMethod
	level              int
	zeroHeader         bool
	comment            string
	modified           time.Time
	maxSize, exactSize *int64
}

// FileCompressionMethod selects the compressionMethod of ZipStream\ZipStream::addFile.
func FileCompressionMethod(method CompressionMethod) FileOption {
	return func(o *fileOptions) { o.method = method }
}

// FileDeflateLevel selects the deflateLevel of ZipStream\ZipStream::addFile.
func FileDeflateLevel(level int) FileOption { return func(o *fileOptions) { o.level = level } }

// FileComment sets the comment of ZipStream\ZipStream::addFile.
func FileComment(comment string) FileOption { return func(o *fileOptions) { o.comment = comment } }

// LastModified sets the lastModificationDateTime of ZipStream\ZipStream::addFile.
func LastModified(t time.Time) FileOption { return func(o *fileOptions) { o.modified = t } }

// MaxSize limits bytes read, like maxSize in ZipStream\ZipStream::addFile.
func MaxSize(size int64) FileOption { return func(o *fileOptions) { o.maxSize = &size } }

// ExactSize reads exactly size bytes, like exactSize in ZipStream\ZipStream::addFile.
func ExactSize(size int64) FileOption { return func(o *fileOptions) { o.exactSize = &size } }

// ZeroHeader sets enableZeroHeader in ZipStream\ZipStream::addFile.
func ZeroHeader(enabled bool) FileOption { return func(o *fileOptions) { o.zeroHeader = enabled } }
