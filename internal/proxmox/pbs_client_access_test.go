package proxmox

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// A token's secret is shown once and printed never: every rendering of the
// value, of a pointer to it and of a struct holding it drops Value, while PBS's
// own answer still decodes into it.
func TestGuard_PBSTokenSecretNeverPrintsItsValue(t *testing.T) {
	t.Parallel()
	const value = "secret-sentinel-0001"
	var secret PBSTokenSecret
	if err := json.Unmarshal([]byte(`{"tokenid":"alice@pbs!token01","value":"`+value+`"}`), &secret); err != nil || secret.Value != value {
		t.Fatalf("PBS's answer decodes to %+v (%v), want the value kept", secret, err)
	}
	holder := struct{ Secret PBSTokenSecret }{secret}
	raw, _ := json.Marshal(holder)
	var logged strings.Builder
	slog.New(slog.NewTextHandler(&logged, nil)).Info("created", "secret", secret)
	for name, rendered := range map[string]string{
		"%v": fmt.Sprintf("%v", secret), "%+v": fmt.Sprintf("%+v", &secret), "%#v": fmt.Sprintf("%#v", holder),
		"json": string(raw), "slog": logged.String(),
	} {
		if strings.Contains(rendered, value) || !strings.Contains(rendered, "alice@pbs!token01") {
			t.Errorf("%s renders %q: want the token id and never the value", name, rendered)
		}
	}
}

// A user id or token name that decodes to more than one path segment is refused
// before anything is sent: the API layer percent-decodes what it hands the client.
func TestPBSAccessIDsAreOnePathSegment(t *testing.T) {
	t.Parallel()
	for _, userid := range []string{"", "..", "alice", "a/b@pbs", "a\\b@pbs", "a\nb@pbs"} {
		if err := validatePBSUserID(userid); err == nil {
			t.Errorf("user id %q is accepted", userid)
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", "a!b"} {
		if err := validatePBSTokenName(name); err == nil {
			t.Errorf("token name %q is accepted", name)
		}
	}
	if err := validatePBSUserID("alice@pbs"); err != nil {
		t.Errorf("alice@pbs refused: %v", err)
	}
}
