package api

import (
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// The PBS area's shared parameters take PBS's own bounds, as its API viewer
// publishes them (NS_MAX_DEPTH_SCHEMA, PROXMOX_CONFIG_DIGEST_SCHEMA, a remote's
// PROXMOX_SAFE_ID): a value at each edge, validated as a request is.
func TestPBSCommonParamsTakePBSsBounds(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	for _, tt := range []struct {
		name  string
		prop  apischema.Property
		value string
		ok    bool
	}{
		{"max_depth", pbsMaxDepthParam, "7", true},
		{"max_depth", pbsMaxDepthParam, "8", false},
		{"digest", pbsDigestParam, digest, true},
		{"digest", pbsDigestParam, strings.ToUpper(digest), false},
		{"remote", pbsRemoteParam, "remote01", true},
		{"remote", pbsRemoteParam, "..", false},
	} {
		props := apischema.Properties{tt.name: tt.prop}
		if err := props.Compile(); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if _, err := props.Validate(map[string]any{tt.name: tt.value}); (err == nil) != tt.ok {
			t.Errorf("%s %q: error %v, want accepted %v", tt.name, tt.value, err, tt.ok)
		}
	}
}
