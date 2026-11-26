package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// TestAccessTokenPolicyRoute follows the datacenter token policy from
// /cluster/options, in Proxmox's shape (a property string parsed into strings),
// to what the token dialogs read: all six keys, or null where none is set.
func TestAccessTokenPolicyRoute(t *testing.T) {
	t.Parallel()
	every := `"token-policy":{"require-expiry":"1","max-lifetime":"86400","default-to-max-lifetime":"1",` +
		`"disallow-expiry-extension":"1","allow-extension-on-regenerate":"1","require-privilege-separation":"1"}`
	for _, tc := range []struct {
		name, options, want string
	}{
		{"every key", `{"data":{"allowed-tags":[],` + every + `}}`,
			`{"require-expiry":true,"max-lifetime":86400,"default-to-max-lifetime":true,` +
				`"disallow-expiry-extension":true,"allow-extension-on-regenerate":true,"require-privilege-separation":true}`},
		{"no policy", `{"data":{"allowed-tags":[]}}`, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app := newAccessReadApp(t, map[string]string{"/api2/json/cluster/options": tc.options},
				func(h *handlers.AccessHandler) []realRoute {
					return []realRoute{{fiber.MethodGet, accessScope + "/token-policy", h.GetTokenPolicy}}
				})
			before := time.Now().Unix()
			status, body := getAccessRead(t, app, accessRoute(accessScope+"/token-policy"))
			if status != fiber.StatusOK {
				t.Fatalf("status = %d (%s), want 200", status, body)
			}
			var got struct {
				TokenPolicy json.RawMessage `json:"token_policy"`
				Now         int64           `json:"now"`
			}
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("decode %s: %v", body, err)
			}
			if string(got.TokenPolicy) != tc.want || got.Now < before || got.Now > time.Now().Unix() {
				t.Errorf("answer %s, want token_policy %s and the server's clock", body, tc.want)
			}
		})
	}
}
