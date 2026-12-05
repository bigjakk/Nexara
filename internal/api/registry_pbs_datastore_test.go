package api

import (
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// The datastore comment is PBS's multi-line DataStoreConfig schema (8192, no
// control character but \n); the listing types keep the one-line schema.
func TestPBSCommentSchemas(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		prop  apischema.Property
		value string
		ok    bool
	}{
		{"store line", pbsDatastoreOptionParams()["comment"], "weekly copy", true},
		{"store lines", pbsDatastoreOptionParams()["comment"], "# a\n- b", true},
		{"store 8192", pbsDatastoreOptionParams()["comment"], strings.Repeat("a", 8192), true},
		{"store 8193", pbsDatastoreOptionParams()["comment"], strings.Repeat("a", 8193), false},
		{"store CR", pbsDatastoreOptionParams()["comment"], "a\rb", false},
		{"store control", pbsDatastoreOptionParams()["comment"], "a\x01b", false},
		{"single newline", pbsSingleLineCommentParam(), "a\nb", false},
		{"single 129", pbsSingleLineCommentParam(), strings.Repeat("a", 129), false},
		{"single ok", pbsSingleLineCommentParam(), "one line", true},
	} {
		props := apischema.Properties{"comment": tt.prop}
		if err := props.Compile(); err != nil {
			t.Fatal(err)
		}
		if _, err := props.Validate(map[string]any{"comment": tt.value}); (err == nil) != tt.ok {
			t.Errorf("%s: error %v, want accepted %v", tt.name, err, tt.ok)
		}
	}
}
