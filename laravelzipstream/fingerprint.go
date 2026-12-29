// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	zipstream "github.com/bowerbird-si/laravel-go-zipstream"
)

// Fingerprint returns the PHP Builder::getFingerprint cache key. Metadata can
// contain scalars, slices, and maps with string keys. Map keys break ties when
// values compare equal because Go maps do not preserve insertion order.
func (b *Builder) Fingerprint(ctx context.Context) (string, error) {
	if b.err != nil {
		return "", b.err
	}
	ctx = b.context(ctx)
	var hashes []string
	for _, e := range b.queue.Entries() {
		file := e.Value.src
		size, known, err := file.Filesize(ctx)
		if err != nil {
			return "", err
		}
		if !known {
			return "", zipstream.ErrSimulationFileUnknown
		}
		hashes = append(hashes, md5Hex(file.SourceKey()+e.ZipPath+strconv.FormatInt(size, 10)+file.Comment()))
	}
	slices.Sort(hashes)
	digest := md5.New()
	for _, entry := range hashes {
		io.WriteString(digest, entry)
	}
	io.WriteString(digest, b.OutputName())
	io.WriteString(digest, b.comment)
	meta := metadataWriter{digest: digest, remaining: maxMetadataBytes, elements: maxMetadataElements}
	if err := writePHPMap(&meta, reflect.ValueOf(b.meta), true, 0); err != nil {
		return "", err
	}
	if meta.err != nil {
		return "", meta.err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

const (
	maxMetadataBytes    = 1 << 20
	maxMetadataElements = 16_384
)

type metadataWriter struct {
	digest              hash.Hash
	remaining, elements int
	err                 error
}

func (w *metadataWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if len(p) > w.remaining {
		w.err = zipstream.ErrLimitExceeded
		return 0, w.err
	}
	w.remaining -= len(p)
	return w.digest.Write(p)
}

func (w *metadataWriter) collection(n int) error {
	if w.err != nil {
		return w.err
	}
	if n > w.elements {
		return zipstream.ErrLimitExceeded
	}
	w.elements -= n
	return nil
}

func writePHPMap(out *metadataWriter, value reflect.Value, byValue bool, depth int) error {
	if err := out.collection(value.Len()); err != nil {
		return err
	}
	// Bound strings before comparing keys or parsing numeric strings during sorting.
	left := out.remaining
	for it := value.MapRange(); it.Next(); {
		left -= len(it.Key().String())
		if left < 0 {
			return zipstream.ErrLimitExceeded
		}
		v := it.Value()
		if v.Kind() == reflect.Interface {
			v = v.Elem()
		}
		if v.Kind() == reflect.String {
			left -= v.Len()
			if left < 0 {
				return zipstream.ErrLimitExceeded
			}
		}
	}
	keys := value.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int {
		return strings.Compare(a.String(), b.String())
	})
	if byValue {
		slices.SortStableFunc(keys, func(a, b reflect.Value) int {
			return comparePHPValues(value.MapIndex(a).Interface(), value.MapIndex(b).Interface())
		})
	}
	fmt.Fprintf(out, "a:%d:{", len(keys))
	for _, key := range keys {
		s := key.String()
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && strconv.FormatInt(n, 10) == s {
			fmt.Fprintf(out, "i:%d;", n)
		} else {
			writePHPString(out, s)
		}
		if err := writePHPValue(out, value.MapIndex(key), depth+1); err != nil {
			return err
		}
	}
	io.WriteString(out, "}")
	return nil
}

func writePHPString(out *metadataWriter, s string) {
	if len(s) > out.remaining {
		out.err = zipstream.ErrLimitExceeded
		return
	}
	fmt.Fprintf(out, "s:%d:\"", len(s))
	io.WriteString(out, s)
	io.WriteString(out, "\";")
}

func writePHPValue(out *metadataWriter, value reflect.Value, depth int) error {
	if out.err != nil {
		return out.err
	}
	if depth > 64 {
		return fmt.Errorf("%w: fingerprint metadata is nested too deeply", zipstream.ErrInvalidConfig)
	}
	if value.Kind() == reflect.Interface {
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.Invalid:
		io.WriteString(out, "N;")
	case reflect.String:
		writePHPString(out, value.String())
	case reflect.Bool:
		if value.Bool() {
			io.WriteString(out, "b:1;")
		} else {
			io.WriteString(out, "b:0;")
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprintf(out, "i:%d;", value.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if value.Uint() > math.MaxInt64 {
			return fmt.Errorf("%w: fingerprint integer exceeds PHP integer range", zipstream.ErrInvalidConfig)
		}
		fmt.Fprintf(out, "i:%d;", value.Uint())
	case reflect.Float32, reflect.Float64:
		fmt.Fprintf(out, "d:%s;", phpFloat(value.Float()))
	case reflect.Slice, reflect.Array:
		if err := out.collection(value.Len()); err != nil {
			return err
		}
		fmt.Fprintf(out, "a:%d:{", value.Len())
		for i := range value.Len() {
			fmt.Fprintf(out, "i:%d;", i)
			if err := writePHPValue(out, value.Index(i), depth+1); err != nil {
				return err
			}
		}
		io.WriteString(out, "}")
	case reflect.Map:
		if value.Type().Key().Kind() == reflect.String {
			return writePHPMap(out, value, false, depth)
		}
		fallthrough
	default:
		return fmt.Errorf("%w: unsupported fingerprint metadata type %s", zipstream.ErrInvalidConfig, value.Type())
	}
	return nil
}

func phpFloat(value float64) string {
	switch {
	case math.IsNaN(value):
		return "NAN"
	case math.IsInf(value, 1):
		return "INF"
	case math.IsInf(value, -1):
		return "-INF"
	}
	abs := math.Abs(value)
	if abs == 0 || abs >= 1e-4 && abs < 1e17 {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(value, 'e', -1, 64), "e")
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	return mantissa + "E" + exponent[:1] + strings.TrimLeft(exponent[1:], "0")
}

func comparePHPValues(a, b any) int {
	left, right := reflect.ValueOf(a), reflect.ValueOf(b)
	if left.Kind() == reflect.String && right.Kind() == reflect.String {
		ln, le := strconv.ParseFloat(strings.TrimSpace(left.String()), 64)
		rn, re := strconv.ParseFloat(strings.TrimSpace(right.String()), 64)
		if le != nil || re != nil {
			return strings.Compare(left.String(), right.String())
		}
		return compareNumbers(ln, rn)
	}
	ln, lok := phpNumber(left)
	rn, rok := phpNumber(right)
	if lok && rok {
		return compareNumbers(ln, rn)
	}
	// PHP sorts arrays after scalars. For equal categories, the key order is stable.
	return int(left.Kind()) - int(right.Kind())
}

func phpNumber(v reflect.Value) (float64, bool) {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		return v.Float(), true
	case reflect.String:
		n, err := strconv.ParseFloat(strings.TrimSpace(v.String()), 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func compareNumbers(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
