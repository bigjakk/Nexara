package proxmox

import (
	"net/url"
	"reflect"
	"testing"
)

// The root namespace is PBS's default and a key a PBS before 2.2 refuses, so only
// a namespace that names one is sent, as PBS's GUI sends it.
func TestSetNSSendsOnlyANamedNamespace(t *testing.T) {
	t.Parallel()
	for ns, want := range map[string]url.Values{"": {}, "ns01/ns02": {"ns": {"ns01/ns02"}}} {
		got := url.Values{}
		setNS(got, ns)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("setNS(%q) = %v, want %v", ns, got, want)
		}
	}
}
