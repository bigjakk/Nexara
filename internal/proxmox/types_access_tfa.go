package proxmox

import (
	"encoding/json"
	"fmt"
)

// AccessTFAEntry is one second factor as Proxmox lists it (TFA.pm
// $TYPED_TFA_ENTRY_SCHEMA). The struct carries exactly the five fields the
// schema names, and nothing else, so no secret Proxmox keeps beside an entry
// (a TOTP key, a recovery code) can reach a caller even if one were sent.
type AccessTFAEntry struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Created     int64  `json:"created"`
	// Enable is true unless Proxmox says otherwise: the schema's default is 1,
	// and a missing key is an enabled entry.
	Enable bool `json:"enable"`
}

// UnmarshalJSON reads enable's default as true and its 0/1/boolean spellings
// through FlexBool.
func (e *AccessTFAEntry) UnmarshalJSON(b []byte) error {
	var raw struct {
		ID          string    `json:"id"`
		Type        string    `json:"type"`
		Description string    `json:"description"`
		Created     FlexInt   `json:"created"`
		Enable      *FlexBool `json:"enable"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*e = AccessTFAEntry{
		ID: raw.ID, Type: raw.Type, Description: raw.Description,
		Created: int64(raw.Created), Enable: raw.Enable == nil || bool(*raw.Enable),
	}
	return nil
}

// AccessUserTFA is one user's second factors with the lock state of GET
// /access/tfa (TFA.pm list_tfa).
type AccessUserTFA struct {
	UserID         string           `json:"userid"`
	Entries        []AccessTFAEntry `json:"entries"`
	TOTPLocked     FlexBool         `json:"totp-locked"`
	TFALockedUntil FlexInt          `json:"tfa-locked-until"`
}

// AccessUserTFATypes is GET /access/users/{userid}/tfa (User.pm
// read_user_tfa_type): the realm's own two-factor type and the types the user
// has configured.
type AccessUserTFATypes struct {
	Realm string   `json:"realm,omitempty"`
	Types []string `json:"types"`
}

// UnmarshalJSON accepts `user` as the array Proxmox sends for multiple=1 (and
// `types`, which its schema names), or as the single type string it sends
// without it.
func (t *AccessUserTFATypes) UnmarshalJSON(b []byte) error {
	var raw struct {
		Realm string          `json:"realm"`
		Types []string        `json:"types"`
		User  json.RawMessage `json:"user"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	t.Realm, t.Types = raw.Realm, raw.Types
	if len(raw.User) > 0 && string(raw.User) != "null" {
		var many []string
		var one string
		switch {
		case json.Unmarshal(raw.User, &many) == nil:
			t.Types = append(t.Types, many...)
		case json.Unmarshal(raw.User, &one) == nil:
			if one != "" {
				t.Types = append(t.Types, one)
			}
		default:
			return fmt.Errorf("user tfa types: unexpected user field (%d bytes)", len(raw.User))
		}
	}
	if t.Types == nil {
		t.Types = []string{}
	}
	return nil
}
