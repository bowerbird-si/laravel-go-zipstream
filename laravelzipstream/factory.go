// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
)

// SourceResolver registers a custom PHP FileContract implementation, as in Zip::extend.
type SourceResolver interface {
	// Name identifies this resolver for deduplication.
	Name() string
	// Supports corresponds to PHP File::supports.
	Supports(source string) bool
	// Make constructs the custom source as in PHP Factory::make.
	Make(source string, zipPath string) (Source, error)
}

type namedResolver struct {
	name string
	impl SourceResolver
}

// Factory is PHP's STS\ZipStream\Factory with a concurrency-safe resolver registry.
// A zero Factory supports direct local paths and disables remote URLs.
type Factory struct {
	mu        sync.RWMutex
	resolvers []namedResolver
	roots     []string
	remote    *zipstream.RemoteClient
}

func isNil(value any) bool {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

// Extend prepends a resolver as in PHP Factory::extend. Existing names take precedence.
func (f *Factory) Extend(resolver SourceResolver) error {
	if isNil(resolver) {
		return fmt.Errorf("%w: nil source resolver", zipstream.ErrInvalidConfig)
	}
	name := strings.TrimSpace(resolver.Name())
	if name == "" {
		return fmt.Errorf("%w: empty source resolver name", zipstream.ErrInvalidConfig)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, existing := range f.resolvers {
		if existing.name == name {
			return nil
		}
	}
	f.resolvers = append([]namedResolver{{name, resolver}}, f.resolvers...)
	return nil
}

// Make resolves a PHP File source, for example Make("/tmp/report.csv", "report.csv").
// For S3, use a configured storage disk with Builder.AddFromDisk.
func (f *Factory) Make(source, zipPath string) (Source, error) {
	f.mu.RLock()
	resolvers := slices.Clone(f.resolvers)
	f.mu.RUnlock()
	for _, resolver := range resolvers {
		if resolver.impl.Supports(source) {
			return resolver.impl.Make(source, zipPath)
		}
	}
	scheme, _, _ := strings.Cut(source, "://")
	if scheme == source {
		return NewLocalFile(source, zipPath, f.roots)
	}
	switch strings.ToLower(scheme) {
	case "http", "https":
		return NewHTTPFile(source, zipPath, f.remote)
	case "s3":
		return nil, fmt.Errorf("%w: use AddFromDisk for S3", ErrUnsupportedSource)
	default:
		return nil, ErrUnsupportedSource
	}
}
