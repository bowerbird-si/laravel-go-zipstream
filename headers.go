// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import (
	"net/http"
	"strings"
)

// HTTPHeaders builds the headers of ZipStream\ZipStream::sendHttpHeaders.
// For example, "my files.zip" is encoded as "my%20files.zip".
func HTTPHeaders(outputName, contentDisposition, contentType string) (http.Header, error) {
	if hasControl(contentDisposition) || hasControl(contentType) {
		return nil, failure("build HTTP headers", ErrInvalidConfig, "invalid header value", nil)
	}
	if outputName != "" {
		name := headerNameSanitizer.Replace(outputName)
		contentDisposition += "; filename*=UTF-8''" + rawURLEncode(strings.Trim(name, " \t\r\n\x00\v"))
	}
	h := make(http.Header, 5)
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", contentDisposition)
	h.Set("Pragma", "public")
	h.Set("Cache-Control", "public, must-revalidate")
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
