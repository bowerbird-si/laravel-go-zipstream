package laravelzipstream_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/bowerbird-si/laravel-go-zipstream/laravelzipstream"
)

func ExampleNewBuilder() {
	builder := laravelzipstream.NewBuilder(laravelzipstream.DefaultConfig(), "reports").
		AddRaw([]byte("quarter,revenue\n"), "report.csv")
	var output bytes.Buffer
	if _, err := builder.WriteTo(context.Background(), &output); err != nil {
		panic(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		panic(err)
	}
	fmt.Println(builder.OutputName(), reader.File[0].Name)
	// Output: reports.zip report.csv
}

func TestDownloadExample(t *testing.T) {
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
	response := laraveltest.New(t, options).Get("/api/reports").AssertOK()
	archive, err := zip.NewReader(bytes.NewReader([]byte(response.Body)), int64(len(response.Body)))
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.File) != 1 || archive.File[0].Name != "report.csv" {
		t.Fatal("expected report.csv in the ZIP archive")
	}
}
