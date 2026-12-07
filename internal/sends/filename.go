package sends

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// maxFileNameLen is the longest stored file name in bytes.
const maxFileNameLen = 255

// fallbackFileName is used when the supplied name has no usable base name.
const fallbackFileName = "upload.bin"

// sanitizeFilename reduces a client-supplied name to a safe base name for use
// in a Content-Disposition header: directories are dropped, quotes,
// backslashes and control characters become underscores and the result is cut
// to 255 bytes on a rune boundary.
func sanitizeFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	base = strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, base)

	if len(base) > maxFileNameLen {
		n := maxFileNameLen
		for n > 0 && !utf8.RuneStart(base[n]) {
			n--
		}
		base = base[:n]
	}

	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return fallbackFileName
	}
	return base
}
