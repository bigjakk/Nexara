package notifications

import (
	"strings"
	"testing"
	"time"
)

func TestDateAndMessageIDHeaders(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for from, domain := range map[string]string{
		"nexara@mail.example.com": "mail.example.com", "Nexara <nexara@example.com>": "example.com",
		"not an address": "localhost", "a@b.com>\r\nBcc: x@y.com": "localhost", "": "localhost",
	} {
		h := DateAndMessageIDHeaders(from, now)
		if !strings.HasPrefix(h, "Date: Tue, 15 Dec 2026 10:00:00 +0000\r\nMessage-ID: <") ||
			!strings.HasSuffix(h, "@"+domain+">\r\n") || strings.Count(h, "\r\n") != 2 {
			t.Errorf("from %q: headers %q, want Message-ID domain %q and exactly two lines", from, h, domain)
		}
	}
}
