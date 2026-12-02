package handlers

import (
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf8"
)

// A download's file name is cut to 255 bytes with its extension kept.
func TestDownloadNameIsBounded(t *testing.T) {
	t.Parallel()
	raw := base64.StdEncoding.EncodeToString([]byte("/x/" + strings.Repeat("é", 300)))
	name := downloadName(raw, true, true)
	if len(name) > 255 || !strings.HasSuffix(name, ".tar.zst") || !utf8.ValidString(name) {
		t.Errorf("name of %d bytes %q, want at most 255, valid UTF-8, ending .tar.zst", len(name), name)
	}
}
