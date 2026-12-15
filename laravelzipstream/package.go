// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"context"
	"fmt"
	"slices"

	laravel "go.laravel.com"
)

var _ laravel.Package = (*Package)(nil)

// Package installs the ZIP builder as PHP's ZipStreamServiceProvider does.
type Package struct {
	configure []func(*Config)
}

// New constructs the Go equivalent of ZipStreamServiceProvider. Configuration
// callbacks, such as func(c *Config) { c.PredictSize = false }, run after env parsing.
func New(configure ...func(cfg *Config)) *Package {
	return &Package{configure: slices.Clone(configure)}
}

// Register installs configuration and the source factory, like PHP's service provider.
func (p *Package) Register(app *laravel.Registrar) error {
	cfg := DefaultConfig()
	cfg.readFrom(app.Env())
	if err := app.Env().Err(); err != nil {
		return fmt.Errorf("laravelzipstream: %w", err)
	}
	for _, configure := range p.configure {
		if configure != nil {
			configure(&cfg)
		}
	}
	cfg = cfg.clone()
	factory, err := configuredFactory(cfg)
	if err != nil {
		return fmt.Errorf("laravelzipstream: %w", err)
	}
	app.Services(&service{config: cfg, factory: factory})
	return nil
}

type service struct {
	config  Config
	factory *Factory
}

// ConfigFrom returns a copy of the PHP zipstream configuration for the app.
// The context must carry an application that installed New().
func ConfigFrom(ctx context.Context) Config {
	return laravel.ServicesOf[*service](ctx).config.clone()
}

// Create starts an app-scoped archive as in PHP Zip::create, for example
// Create(r.Context(), "reports").AddRaw(data, "report.csv").
func Create(ctx context.Context, name string) *Builder {
	svc := laravel.ServicesOf[*service](ctx)
	return newBuilder(ctx, svc.config, svc.factory, name)
}

// Extend installs a custom file resolver for the application, as in PHP Zip::extend.
func Extend(ctx context.Context, resolver SourceResolver) error {
	return laravel.ServicesOf[*service](ctx).factory.Extend(resolver)
}
