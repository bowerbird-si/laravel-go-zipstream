// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import (
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// CompressionMethod corresponds to ZipStream\CompressionMethod.
type CompressionMethod uint16

const (
	// Store writes uncompressed data, like ZipStream\CompressionMethod::STORE.
	Store CompressionMethod = 0x0000
	// Deflate writes raw DEFLATE data, like ZipStream\CompressionMethod::DEFLATE.
	Deflate CompressionMethod = 0x0008
)

// String returns the lowercase compression method name.
func (m CompressionMethod) String() string {
	switch m {
	case Store:
		return "store"
	case Deflate:
		return "deflate"
	default:
		return fmt.Sprintf("CompressionMethod(%d)", uint16(m))
	}
}

// ParseCompressionMethod parses a compression method such as "deflate".
func ParseCompressionMethod(s string) (CompressionMethod, error) {
	switch strings.ToLower(s) {
	case "store":
		return Store, nil
	case "deflate":
		return Deflate, nil
	default:
		return 0, failure("parse compression method", ErrInvalidConfig, "expected store or deflate", nil)
	}
}

// OperationMode corresponds to ZipStream\OperationMode.
type OperationMode uint8

const (
	// ModeNormal streams output, like ZipStream\OperationMode::NORMAL.
	ModeNormal OperationMode = iota
	// ModeSimulateStrict forecasts sizes without reading payloads, like ZipStream\OperationMode::SIMULATE_STRICT.
	ModeSimulateStrict
	// ModeSimulateLax can read payloads during forecasting, like ZipStream\OperationMode::SIMULATE_LAX.
	ModeSimulateLax
)

// String returns the operation mode name.
func (m OperationMode) String() string {
	switch m {
	case ModeNormal:
		return "normal"
	case ModeSimulateStrict:
		return "simulate_strict"
	case ModeSimulateLax:
		return "simulate_lax"
	default:
		return fmt.Sprintf("OperationMode(%d)", uint8(m))
	}
}

// ConflictStrategy corresponds to the conflict_strategy setting of STS\ZipStream\Queue.
type ConflictStrategy uint8

const (
	// ConflictSkip keeps the existing queue item.
	ConflictSkip ConflictStrategy = iota
	// ConflictReplace replaces the existing queue item in place.
	ConflictReplace
	// ConflictRename appends a numbered suffix to the incoming item's path.
	ConflictRename
)

// String returns the Laravel conflict strategy name.
func (s ConflictStrategy) String() string {
	switch s {
	case ConflictSkip:
		return "skip"
	case ConflictReplace:
		return "replace"
	case ConflictRename:
		return "rename"
	default:
		return fmt.Sprintf("ConflictStrategy(%d)", uint8(s))
	}
}

// ParseConflictStrategy parses an STS\ZipStream\Queue strategy such as "rename".
func ParseConflictStrategy(s string) (ConflictStrategy, error) {
	switch strings.ToLower(s) {
	case "skip":
		return ConflictSkip, nil
	case "replace":
		return ConflictReplace, nil
	case "rename":
		return ConflictRename, nil
	default:
		return 0, failure("parse conflict strategy", ErrInvalidConfig, "expected skip, replace, or rename", nil)
	}
}

const (
	// VersionStore is ZipStream\Version::STORE.
	VersionStore uint16 = 0x000A
	// VersionDeflate is ZipStream\Version::DEFLATE.
	VersionDeflate uint16 = 0x0014
	// VersionZip64 is ZipStream\Version::ZIP64.
	VersionZip64 uint16 = 0x002D
	// VersionMadeBy is ZipStream\ZipStream::ZIP_VERSION_MADE_BY.
	VersionMadeBy uint16 = 0x0603
	// BitZeroHeader is ZipStream\GeneralPurposeBitFlag::ZERO_HEADER.
	BitZeroHeader uint16 = 1 << 3
	// BitEFS is ZipStream\GeneralPurposeBitFlag::EFS.
	BitEFS uint16 = 1 << 11
)

// Config holds ZipStream\ZipStream::__construct options and Go resource limits.
// Start with DefaultConfig when setting fields directly.
type Config struct {
	// OperationMode selects streaming or simulation.
	OperationMode OperationMode
	// Comment is the archive comment, up to 65535 bytes.
	Comment string
	// DefaultCompressionMethod is the default entry compression method.
	DefaultCompressionMethod CompressionMethod
	// DefaultDeflateLevel is the default raw DEFLATE level.
	DefaultDeflateLevel int
	// EnableZip64 permits ZIP64 records.
	EnableZip64 bool
	// DefaultEnableZeroHeader puts sizes and CRC in a descriptor by default.
	DefaultEnableZeroHeader bool
	// SendHTTPHeaders enables the HTTPHeaderCallback on the first output write.
	SendHTTPHeaders bool
	// HTTPHeaderCallback receives individual response header names and values.
	HTTPHeaderCallback func(name, value string)
	// OutputName is the suggested download name.
	OutputName string
	// ContentDisposition is the HTTP disposition, typically "attachment".
	ContentDisposition string
	// ContentType is the HTTP response media type.
	ContentType string
	// FlushOutput invokes a supported flush method after each write.
	FlushOutput bool
	// ChunkSize bounds the reusable input buffer.
	ChunkSize int
	// MaxEntries limits central directory entry count.
	MaxEntries int
	// MaxCentralDirectoryBytes limits retained central directory data.
	MaxCentralDirectoryBytes uint64
	// MaxArchiveBytes bounds the output size. Zero enables the format's limit.
	MaxArchiveBytes uint64
	// Clock supplies time for entries without an explicit modification time.
	Clock func() time.Time
}

// DefaultConfig returns defaults for ZipStream\ZipStream::__construct with Go resource limits.
func DefaultConfig() Config {
	return Config{
		DefaultCompressionMethod: Deflate, DefaultDeflateLevel: 6,
		EnableZip64: true, DefaultEnableZeroHeader: true,
		ContentDisposition: "attachment", ContentType: "application/x-zip",
		ChunkSize: 64 * 1024, MaxEntries: 100_000, MaxCentralDirectoryBytes: 32 << 20,
		Clock: time.Now,
	}
}

// Validate checks supported modes, size limits, and HTTP header values.
func (c Config) Validate() error {
	const op = "validate config"
	switch {
	case c.OperationMode > ModeSimulateLax:
		return failure(op, ErrInvalidConfig, "unsupported operation mode", nil)
	case len(c.Comment) > max16:
		return failure(op, ErrInvalidConfig, "archive comment exceeds 65535 bytes", nil)
	case strings.Contains(c.Comment, eocdSignature):
		return failure(op, ErrInvalidConfig, "archive comment contains EOCD signature", nil)
	case !validMethod(c.DefaultCompressionMethod):
		return failure(op, ErrInvalidConfig, "unsupported compression method", nil)
	case !validLevel(c.DefaultDeflateLevel):
		return failure(op, ErrInvalidConfig, "deflate level must be between -1 and 9", nil)
	case c.ChunkSize < 4*1024 || c.ChunkSize > 1024*1024:
		return failure(op, ErrInvalidConfig, "chunk size must be between 4 KiB and 1 MiB", nil)
	case c.MaxEntries < 1:
		return failure(op, ErrInvalidConfig, "max entries must be positive", nil)
	case c.MaxCentralDirectoryBytes < 1024:
		return failure(op, ErrInvalidConfig, "central directory limit must be at least 1 KiB", nil)
	case c.Clock == nil:
		return failure(op, ErrInvalidConfig, "clock is nil", nil)
	}
	_, err := HTTPHeaders(c.OutputName, c.ContentDisposition, c.ContentType)
	return err
}

func validMethod(m CompressionMethod) bool { return m == Store || m == Deflate }
func validLevel(level int) bool            { return level >= -1 && level <= 9 }

// String describes the archive settings with sensitive fields omitted.
func (c Config) String() string { return "zipstream.Config " + c.LogValue().String() }

// GoString describes the archive settings for Go-syntax formatting.
func (c Config) GoString() string { return c.String() }

// LogValue exposes archive settings with free-form strings and callbacks omitted.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("operation_mode", c.OperationMode.String()),
		slog.String("compression_method", c.DefaultCompressionMethod.String()),
		slog.Int("deflate_level", c.DefaultDeflateLevel),
		slog.Bool("zip64", c.EnableZip64),
		slog.Bool("zero_header", c.DefaultEnableZeroHeader),
		slog.Bool("send_http_headers", c.SendHTTPHeaders),
		slog.Bool("flush_output", c.FlushOutput),
		slog.Int("chunk_size", c.ChunkSize),
		slog.Int("max_entries", c.MaxEntries),
		slog.Uint64("max_central_directory_bytes", c.MaxCentralDirectoryBytes),
		slog.Uint64("max_archive_bytes", c.MaxArchiveBytes),
	)
}

// Option sets a constructor option of ZipStream\ZipStream::__construct or a Go resource limit.
type Option func(*Config)

// WithConfig replaces the full configuration.
func WithConfig(value Config) Option {
	return func(c *Config) { *c = value }
}

// WithOperationMode selects the operationMode of ZipStream\ZipStream::__construct.
func WithOperationMode(value OperationMode) Option {
	return func(c *Config) { c.OperationMode = value }
}

// WithComment sets the comment of ZipStream\ZipStream::__construct.
func WithComment(value string) Option {
	return func(c *Config) { c.Comment = value }
}

// WithDefaultCompressionMethod sets the defaultCompressionMethod of ZipStream\ZipStream::__construct.
func WithDefaultCompressionMethod(value CompressionMethod) Option {
	return func(c *Config) { c.DefaultCompressionMethod = value }
}

// WithDefaultDeflateLevel sets the defaultDeflateLevel of ZipStream\ZipStream::__construct.
func WithDefaultDeflateLevel(value int) Option {
	return func(c *Config) { c.DefaultDeflateLevel = value }
}

// WithEnableZip64 sets enableZip64 in ZipStream\ZipStream::__construct.
func WithEnableZip64(value bool) Option {
	return func(c *Config) { c.EnableZip64 = value }
}

// WithDefaultEnableZeroHeader sets defaultEnableZeroHeader in ZipStream\ZipStream::__construct.
func WithDefaultEnableZeroHeader(value bool) Option {
	return func(c *Config) { c.DefaultEnableZeroHeader = value }
}

// WithSendHTTPHeaders sets sendHttpHeaders in ZipStream\ZipStream::__construct.
func WithSendHTTPHeaders(value bool) Option {
	return func(c *Config) { c.SendHTTPHeaders = value }
}

// WithHTTPHeaderCallback sets httpHeaderCallback in ZipStream\ZipStream::__construct.
func WithHTTPHeaderCallback(value func(name, value string)) Option {
	return func(c *Config) { c.HTTPHeaderCallback = value }
}

// WithOutputName sets outputName in ZipStream\ZipStream::__construct.
func WithOutputName(value string) Option {
	return func(c *Config) { c.OutputName = value }
}

// WithContentDisposition sets contentDisposition in ZipStream\ZipStream::__construct.
func WithContentDisposition(value string) Option {
	return func(c *Config) { c.ContentDisposition = value }
}

// WithContentType sets contentType in ZipStream\ZipStream::__construct.
func WithContentType(value string) Option {
	return func(c *Config) { c.ContentType = value }
}

// WithFlushOutput sets flushOutput in ZipStream\ZipStream::__construct.
func WithFlushOutput(value bool) Option {
	return func(c *Config) { c.FlushOutput = value }
}

// WithChunkSize sets the size of the reusable payload buffer.
func WithChunkSize(value int) Option {
	return func(c *Config) { c.ChunkSize = value }
}

// WithMaxEntries sets the entry count limit.
func WithMaxEntries(value int) Option {
	return func(c *Config) { c.MaxEntries = value }
}

// WithMaxCentralDirectoryBytes sets the central directory memory limit.
func WithMaxCentralDirectoryBytes(value uint64) Option {
	return func(c *Config) { c.MaxCentralDirectoryBytes = value }
}

// WithMaxArchiveBytes sets the total archive byte limit.
func WithMaxArchiveBytes(value uint64) Option {
	return func(c *Config) { c.MaxArchiveBytes = value }
}

// WithClock sets the source of default modification times.
func WithClock(value func() time.Time) Option {
	return func(c *Config) { c.Clock = value }
}
