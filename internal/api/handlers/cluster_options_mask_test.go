package handlers

import (
	"strings"
	"testing"
)

func TestMaskProxyCredentials(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, in, want, secret string }{
		{"user and password", "http://user:secret@192.0.2.40:3128/", "http://(set)@192.0.2.40:3128/", "secret"},
		{"hash in the password", "http://svc@example.com:#Pw9x@192.0.2.40:3128/", "http://(set)@192.0.2.40:3128/", "Pw9x"},
		{"question mark in the password", "http://svc:12?ab@192.0.2.40:3128/", "http://(set)@192.0.2.40:3128/", "12?ab"},
		{"no credentials", "http://192.0.2.40:3128/", "http://192.0.2.40:3128/", ""},
		{"no scheme", "svc:pw@192.0.2.40:3128", "(set)", "pw"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := maskProxyCredentials(tt.in)
			if got != tt.want || (tt.secret != "" && strings.Contains(got, tt.secret)) {
				t.Fatalf("maskProxyCredentials(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
