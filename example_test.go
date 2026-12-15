package zipstream_test

import (
	"archive/zip"
	"bytes"
	"fmt"

	"github.com/bowerbird-si/laravel-go-zipstream"
)

func Example() {
	var output bytes.Buffer
	stream, err := zipstream.New(&output)
	if err != nil {
		panic(err)
	}
	if err := stream.AddFile("hello.txt", []byte("Hello, ZIP!")); err != nil {
		panic(err)
	}
	if _, err := stream.Finish(); err != nil {
		panic(err)
	}

	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		panic(err)
	}
	fmt.Println(archive.File[0].Name)
	// Output: hello.txt
}
