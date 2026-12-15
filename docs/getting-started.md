# Getting started

Install `laravel-go-zipstream`, register the package on your Laravel for Go application, and stream a ZIP download with predicted `Content-Length` in minutes.

## Prerequisites

- Go 1.27 or newer
- `go.laravel.com` v0.3.0 (when using the `laravelzipstream` adapter; the root `zipstream` package has zero third-party dependencies)

## Install

```sh
go get github.com/bowerbird-si/laravel-go-zipstream
```

## Stream a ZIP download in Laravel for Go

Register `laravelzipstream.New()` in `laravel.Options.Packages`, then build and return a streamed `*web.Response` from any route handler:

```go
package main

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-zipstream/laravelzipstream"
)

func appOptions() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{laravelzipstream.New()},
		Routes: laravel.Routes{
			API: func(routes *routing.Router, _ *config.Config) {
				routes.Get("/reports", func(r *web.Request) *web.Response {
					return laravelzipstream.Create(r.Context(), "reports").
						AddRaw([]byte("quarter,revenue\n"), "report.csv").
						Response()
				})
			},
		},
	}
}
```

When `PredictSize` is enabled (the default) and every entry uses `zipstream.Store` with a known size, `Response()` predicts the exact byte length before headers are written and sets `Content-Length`, `Content-Disposition: attachment; filename*=UTF-8''reports.zip`, `Content-Type: application/x-zip`, and `X-Accel-Buffering: no`.

## Use the standalone core engine

Import the root `zipstream` package directly from any Go service, worker, or CLI without `go.laravel.com`:

```go
package main

import (
	"bytes"
	"fmt"

	"github.com/bowerbird-si/laravel-go-zipstream"
)

func main() {
	var output bytes.Buffer
	stream, err := zipstream.New(&output)
	if err != nil {
		panic(err)
	}
	if err := stream.AddFile("hello.txt", []byte("Hello, ZIP!")); err != nil {
		panic(err)
	}
	size, err := stream.Finish()
	if err != nil {
		panic(err)
	}
	fmt.Println(size)
}
```

## Next

- Adjust defaults and limits in [Configuration](configuration.md).
- Build disk-backed downloads, cache tees, and custom sources in the [Cookbook](cookbook.md).
- Review path validation and remote URL controls in [Security](security.md).
