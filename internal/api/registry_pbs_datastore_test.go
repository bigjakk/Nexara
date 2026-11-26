package api

import (
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// A datastore's comment is PBS's SINGLE_LINE_COMMENT_SCHEMA: one line of at
// most 128 characters, refused here, before PBS, as PBS refuses it.
func TestPBSDatastoreCommentIsOneLine(t *testing.T) {
	t.Parallel()
	props := apischema.Properties{"comment": pbsDatastoreOptionParams()["comment"]}
	if err := props.Compile(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		value string
		ok    bool
	}{
		{"weekly copy to datastore02", true},
		{"first line\nsecond line", false},
		{strings.Repeat("a", 129), false},
	} {
		if _, err := props.Validate(map[string]any{"comment": tt.value}); (err == nil) != tt.ok {
			t.Errorf("%q: error %v, want accepted %v", tt.value, err, tt.ok)
		}
	}
}
