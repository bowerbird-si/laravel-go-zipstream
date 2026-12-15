# Getting started

This page shows how to add laravel-go-zipstream to a project and where to go from there.

Add the module:

```sh
go get github.com/bowerbird-si/laravel-go-zipstream
```

Then follow the quick start in the [README](https://github.com/bowerbird-si/laravel-go-zipstream#quick-start).

## Stream a Laravel download

Register the package in your application's options and use the request context in the route.
This route returns `reports.zip` with a `report.csv` entry.

```go
options := laravel.Options{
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
```

The example uses `go.laravel.com`, its `config`, `routing`, and `web` packages, and
`github.com/bowerbird-si/laravel-go-zipstream/laravelzipstream`. For direct output, use
`NewBuilder(DefaultConfig(), name)` and `WriteTo(ctx, writer)`.

The response includes Content-Length when every entry uses Store compression and can supply its size.
To read from storage, call `AddFromDisk(diskName, sourcePath)` with a disk configured by the app.
See the [PHP migration guide](migrating-from-php.md) for call mappings and the differences in remote
sources, filename handling, and handoff.
