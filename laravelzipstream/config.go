// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
	"go.laravel.com/config"
)

// Config contains the PHP zipstream.php settings and Go resource limits.
// Start with DefaultConfig and change the fields your application needs.
type Config struct {
	// PredictSize corresponds to PHP predict_size.
	PredictSize bool
	// CompressionMethod corresponds to PHP compression_method.
	CompressionMethod zipstream.CompressionMethod
	// DeflateLevel controls the level passed to ZipStream's compressor.
	DeflateLevel int
	// ASCIIFilenames corresponds to PHP ascii_filenames.
	ASCIIFilenames bool
	// ConflictStrategy corresponds to PHP conflict_strategy.
	ConflictStrategy zipstream.ConflictStrategy
	// CaseInsensitiveConflicts corresponds to PHP case_insensitive_conflicts.
	CaseInsensitiveConflicts bool
	// EnableZip64 corresponds to ZipStream's enableZip64 option.
	EnableZip64 bool
	// EnableZeroHeader corresponds to ZipStream's defaultEnableZeroHeader option.
	EnableZeroHeader bool
	// AllowedRoots confines direct local reads and writes to these directories when set.
	AllowedRoots []string
	// RemotePolicy controls network access for PHP HttpFile sources.
	RemotePolicy zipstream.RemotePolicy
	// ChunkSize bounds the payload buffer.
	ChunkSize int
	// MaxEntries bounds the number of archive entries.
	MaxEntries int
	// MaxCentralDirectoryBytes bounds retained central directory bytes.
	MaxCentralDirectoryBytes uint64
	// MaxArchiveBytes bounds the archive output when nonzero.
	MaxArchiveBytes uint64
	// MaxRawBytes bounds aggregate in-memory bytes retained by AddRaw.
	MaxRawBytes uint64
	// Clock supplies timestamps when a source has no modification time.
	Clock func() time.Time
	// Resolvers registers custom sources as with PHP Factory::extend.
	Resolvers []SourceResolver
}

// DefaultConfig returns the defaults from PHP config/zipstream.php with Go limits.
func DefaultConfig() Config {
	core := zipstream.DefaultConfig()
	return Config{
		PredictSize: true, CompressionMethod: zipstream.Store, DeflateLevel: core.DefaultDeflateLevel,
		ASCIIFilenames: true, ConflictStrategy: zipstream.ConflictSkip, CaseInsensitiveConflicts: true,
		EnableZip64: true, EnableZeroHeader: true, RemotePolicy: zipstream.DefaultRemotePolicy(),
		ChunkSize: core.ChunkSize, MaxEntries: core.MaxEntries,
		MaxCentralDirectoryBytes: core.MaxCentralDirectoryBytes, MaxRawBytes: 64 << 20,
	}
}

func (c Config) clone() Config {
	c.AllowedRoots = slices.Clone(c.AllowedRoots)
	c.RemotePolicy.AllowedHosts = slices.Clone(c.RemotePolicy.AllowedHosts)
	c.Resolvers = slices.Clone(c.Resolvers)
	return c
}

func (c Config) core() zipstream.Config {
	core := zipstream.DefaultConfig()
	core.DefaultCompressionMethod = c.CompressionMethod
	core.DefaultDeflateLevel = c.DeflateLevel
	core.EnableZip64 = c.EnableZip64
	core.DefaultEnableZeroHeader = c.EnableZeroHeader
	core.ChunkSize = c.ChunkSize
	core.MaxEntries = c.MaxEntries
	core.MaxCentralDirectoryBytes = c.MaxCentralDirectoryBytes
	core.MaxArchiveBytes = c.MaxArchiveBytes
	if c.Clock != nil {
		core.Clock = c.Clock
	}
	return core
}

// Validate checks the PHP ZIP settings and the Go limits at startup.
func (c Config) Validate() error {
	_, err := configuredFactory(c)
	return err
}

func configuredFactory(c Config) (*Factory, error) {
	if err := c.core().Validate(); err != nil {
		return nil, err
	}
	if c.DeflateLevel < 0 {
		return nil, fmt.Errorf("%w: deflate level must be between 0 and 9", zipstream.ErrInvalidConfig)
	}
	if c.MaxRawBytes == 0 {
		return nil, fmt.Errorf("%w: max raw bytes must be positive", zipstream.ErrInvalidConfig)
	}
	if c.RemotePolicy.AllowPrivateIPs {
		return nil, fmt.Errorf("%w: remote sources require public IP addresses", zipstream.ErrInvalidConfig)
	}
	if c.ConflictStrategy > zipstream.ConflictRename {
		return nil, fmt.Errorf("%w: unsupported conflict strategy", zipstream.ErrInvalidConfig)
	}
	for _, root := range c.AllowedRoots {
		if strings.TrimSpace(root) == "" || strings.ContainsRune(root, 0) {
			return nil, fmt.Errorf("%w: invalid allowed root", zipstream.ErrInvalidConfig)
		}
	}
	client, err := zipstream.NewRemoteClient(c.RemotePolicy)
	if err != nil {
		return nil, err
	}
	factory := &Factory{roots: slices.Clone(c.AllowedRoots), remote: client}
	for _, resolver := range c.Resolvers {
		if err := factory.Extend(resolver); err != nil {
			return nil, err
		}
	}
	return factory, nil
}

// String describes the public ZIP settings without paths or resolver values.
func (c Config) String() string { return "laravelzipstream.Config " + c.LogValue().String() }

// GoString describes the same ZIP settings when printed with %#v.
func (c Config) GoString() string { return c.String() }

// LogValue provides the non-sensitive ZIP settings for structured logging.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Bool("predict_size", c.PredictSize),
		slog.String("compression_method", c.CompressionMethod.String()),
		slog.Int("deflate_level", c.DeflateLevel),
		slog.Bool("ascii_filenames", c.ASCIIFilenames),
		slog.String("conflict_strategy", c.ConflictStrategy.String()),
		slog.Bool("case_insensitive_conflicts", c.CaseInsensitiveConflicts),
		slog.Bool("enable_zip64", c.EnableZip64),
		slog.Bool("enable_zero_header", c.EnableZeroHeader),
		slog.Bool("allow_remote_files", c.RemotePolicy.AllowRemoteURLs),
	)
}

func (c *Config) readFrom(env *config.Env) {
	c.PredictSize = env.Bool("ZIPSTREAM_PREDICT_SIZE", c.PredictSize)
	c.CompressionMethod = env.Value("ZIPSTREAM_COMPRESSION_METHOD", c.CompressionMethod, zipstream.ParseCompressionMethod)
	c.DeflateLevel = env.Int("ZIPSTREAM_DEFLATE_LEVEL", c.DeflateLevel)
	c.ASCIIFilenames = env.Bool("ZIPSTREAM_ASCII_FILENAMES", c.ASCIIFilenames)
	c.ConflictStrategy = env.Value("ZIPSTREAM_CONFLICT_STRATEGY", c.ConflictStrategy, zipstream.ParseConflictStrategy)
	c.CaseInsensitiveConflicts = env.Bool("ZIPSTREAM_CASE_INSENSITIVE_CONFLICTS", c.CaseInsensitiveConflicts)
	c.EnableZip64 = env.Bool("ZIPSTREAM_ENABLE_ZIP64", c.EnableZip64)
	c.EnableZeroHeader = env.Bool("ZIPSTREAM_ENABLE_ZERO_HEADER", c.EnableZeroHeader)
	c.AllowedRoots = env.List("ZIPSTREAM_ALLOWED_ROOTS")
	c.RemotePolicy.AllowRemoteURLs = env.Bool("ZIPSTREAM_ALLOW_REMOTE_FILES", c.RemotePolicy.AllowRemoteURLs)
	c.RemotePolicy.AllowInsecureHTTP = env.Bool("ZIPSTREAM_ALLOW_INSECURE_HTTP", c.RemotePolicy.AllowInsecureHTTP)
	c.RemotePolicy.AllowedHosts = env.List("ZIPSTREAM_ALLOWED_REMOTE_HOSTS")
	c.RemotePolicy.MaxFileSize = env.Value("ZIPSTREAM_REMOTE_MAX_FILE_SIZE", c.RemotePolicy.MaxFileSize, func(raw string) (int64, error) {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("must be a positive byte count")
		}
		return n, nil
	})
	c.MaxRawBytes = env.Value("ZIPSTREAM_MAX_RAW_BYTES", c.MaxRawBytes, func(raw string) (uint64, error) {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || n == 0 {
			return 0, fmt.Errorf("must be a positive byte count")
		}
		return n, nil
	})
}
