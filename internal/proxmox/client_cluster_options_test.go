package proxmox

import (
	"encoding/json"
	"reflect"
	"testing"
)

// GET /cluster/options re-encodes ClusterOptions, so an option the struct does not name never
// reaches the SPA. The body is PVE's shape: parse_datacenter_config (DataCenterConfig.pm) gives
// the property options as objects (a boolean as 1/0), consent-text and location as stored, and
// get_options (Cluster.pm) adds allowed-tags as an array.
func TestClusterOptionsCarryEveryDatacenterOption(t *testing.T) {
	t.Parallel()
	const pve = `{
		"replication": {"type": "secure", "network": "192.0.2.0/24"},
		"u2f": {"appid": "https://pve.example.com"},
		"webauthn": {"rp": "pve.example.com", "origin": "https://pve.example.com:8006",
			"id": "pve.example.com", "allow-subdomains": 0},
		"token-policy": {"require-expiry": 1, "max-lifetime": 2592000},
		"consent-text": "aHogY29uc2VudA==",
		"location": "latitude=12.5,longitude=-45.25",
		"allowed-tags": ["tag01", "tag02"]
	}`
	var opts ClusterOptions
	if err := json.Unmarshal([]byte(pve), &opts); err != nil {
		t.Fatalf("decode: %v", err)
	}
	raw, err := json.Marshal(opts)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode the re-encoded options: %v", err)
	}
	for key, want := range map[string]any{
		"replication": map[string]any{"type": "secure", "network": "192.0.2.0/24"},
		"u2f":         map[string]any{"appid": "https://pve.example.com"},
		"webauthn": map[string]any{"rp": "pve.example.com", "origin": "https://pve.example.com:8006",
			"id": "pve.example.com", "allow-subdomains": "0"},
		"token-policy": map[string]any{"require-expiry": "1", "max-lifetime": "2592000"},
		"consent-text": "aHogY29uc2VudA==",
		"location":     "latitude=12.5,longitude=-45.25",
		"allowed-tags": []any{"tag01", "tag02"},
	} {
		if !reflect.DeepEqual(got[key], want) {
			t.Errorf("%s = %#v, want %#v", key, got[key], want)
		}
	}
}
