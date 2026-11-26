package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// PBS's stale-digest bail is a 409 a dialog can offer Reload on; any other PBS
// refusal keeps mapProxmoxError's answer and PBS's own sentence. Both arrive as
// the client reads a bail!: a 400 whose body is the text.
func TestMapPBSConfigError(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		message string
		status  int
		want    string
	}{
		{"detected modified configuration - file changed by other user? Try again.",
			http.StatusConflict, pbsConfigChangedMessage},
		{"source and target datastore can't be the same",
			http.StatusBadGateway, "source and target datastore can't be the same"},
	} {
		err := fmt.Errorf("update sync job s-0000000a-0001: %w",
			&proxmox.APIError{StatusCode: http.StatusBadRequest, Message: tt.message})
		var fe *fiber.Error
		if !errors.As(mapPBSConfigError(err), &fe) || fe.Code != tt.status || fe.Message != tt.want {
			t.Errorf("%q maps to %v, want %d %q", tt.message, mapPBSConfigError(err), tt.status, tt.want)
		}
	}
}
