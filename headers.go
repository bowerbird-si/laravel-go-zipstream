// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// HTTPHeaders builds the headers of ZipStream\ZipStream::sendHttpHeaders.
// For example, "my files.zip" is encoded as "my%20files.zip".
func HTTPHeaders(outputName, contentDisposition, contentType string) (http.Header, error) {
	if hasControl(contentDisposition) || hasControl(contentType) {
		return nil, failure("build HTTP headers", ErrInvalidConfig, "invalid header value", nil)
	}
	if outputName != "" {
		const maxNameBytes = 1024
		if len(outputName) > maxNameBytes || !utf8.ValidString(outputName) || strings.ContainsAny(outputName, "/\\") || strings.IndexFunc(outputName, unicode.IsControl) >= 0 {
			return nil, failure("build HTTP headers", ErrInvalidConfig, "invalid download name", nil)
		}
		name := strings.TrimSpace(headerNameSanitizer.Replace(outputName))
		encoded := rawURLEncode(name)
		if !safeZipPath(name) || len(encoded) > maxNameBytes {
			return nil, failure("build HTTP headers", ErrInvalidConfig, "invalid download name", nil)
		}
		contentDisposition += "; filename*=UTF-8''" + encoded
	}
	h := make(http.Header, 4)
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", contentDisposition)
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Transfer-Encoding", "binary")
	return h, nil
}

var headerNameSanitizer = strings.NewReplacer("\"", "", "'", "", "\\", "", ";", "", "\r", "", "\n", "", "\x00", "")

func rawURLEncode(s string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		b := s[i]
		if asciiLetter(b) || b >= '0' && b <= '9' || strings.ContainsRune("-_.~", rune(b)) {
			out.WriteByte(b)
		} else {
			out.WriteByte('%')
			out.WriteByte(hex[b>>4])
			out.WriteByte(hex[b&15])
		}
	}
	return out.String()
}
