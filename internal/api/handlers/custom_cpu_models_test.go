package handlers

import (
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/proxmox"
)

func TestMapCustomCPUError(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"a node without the routes", &proxmox.APIError{StatusCode: 501, Message: "Method 'GET /cluster/qemu/custom-cpu-models' not implemented"}, fiber.StatusNotImplemented},
		{"a stale digest", mappingAPIError("detected modified configuration - file changed by other user? Try again."), fiber.StatusConflict},
		{"a taken name", mappingAPIError("custom CPU model 'model01' already exists\n"), fiber.StatusConflict},
		{"a missing model", mappingAPIError("custom CPU model 'model01' does not exist\n"), fiber.StatusNotFound},
		{"another failure", errors.New("boom"), fiber.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wantStatus(t, mapCustomCPUError(tt.err), tt.want)
		})
	}
}
