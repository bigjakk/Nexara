package proxmox

import (
	"encoding/json"
	"log/slog"
)

// The access control of a Proxmox Backup Server (src/api2/access, pbs-api-types
// user.rs): users, their API tokens and the realms they live in, each under
// PBS's own names so that what a read answers can be sent back as it was.

// PBSToken is one API token as PBS lists it: on a user's list, and on the
// per-user token list, which adds the token's name beside its full id. Its
// secret is never part of a read.
type PBSToken struct {
	TokenID   string    `json:"tokenid"`
	TokenName string    `json:"token-name,omitempty"`
	Comment   string    `json:"comment,omitempty"`
	Enable    *FlexBool `json:"enable,omitempty"`
	Expire    FlexInt   `json:"expire,omitempty"`
	// Digest is the digest of user.cfg, set on a single token's read.
	Digest string `json:"digest,omitempty"`
}

// PBSUser is one user as PBS lists it (GET /access/users, with Tokens when
// include_tokens is set) or reads it. Enable is absent while the account is
// enabled, which PBS does not write; Expire is 0 (absent) for never.
type PBSUser struct {
	UserID    string     `json:"userid"`
	Comment   string     `json:"comment,omitempty"`
	Email     string     `json:"email,omitempty"`
	Firstname string     `json:"firstname,omitempty"`
	Lastname  string     `json:"lastname,omitempty"`
	Enable    *FlexBool  `json:"enable,omitempty"`
	Expire    FlexInt    `json:"expire,omitempty"`
	Tokens    []PBSToken `json:"tokens,omitempty"`
	// TOTPLocked and TFALockedUntil say the user is locked out of a second
	// factor (the list's TFA Lock column).
	TOTPLocked     FlexBool `json:"totp-locked,omitempty"`
	TFALockedUntil *int64   `json:"tfa-locked-until,omitempty"`
	// Digest is the digest of user.cfg, set on a single user's read.
	Digest string `json:"digest,omitempty"`
}

// PBSRealm is one realm of GET /access/domains: the choices of a user's realm.
type PBSRealm struct {
	Realm   string   `json:"realm"`
	Type    string   `json:"type"`
	Comment string   `json:"comment,omitempty"`
	Default FlexBool `json:"default,omitempty"`
}

// PBSTokenSecret is a token's secret, as PBS answers it once: on create
// (tokenid and value) and on a regenerate (the token's id as the caller named
// it, and the secret). It is never part of a read and never stored but for
// Nexara's own rotated secret. Every rendering drops Value, so a %v or %#v, a
// slog attribute or a json.Marshal of it, or of anything holding one, cannot
// carry it; decoding PBS's answer is unaffected.
type PBSTokenSecret struct {
	TokenID string `json:"tokenid"`
	Value   string `json:"value"`
}

// String is the token's id alone.
func (s PBSTokenSecret) String() string { return "PBS token " + s.TokenID + " (secret redacted)" }

// GoString is String, for %#v.
func (s PBSTokenSecret) GoString() string { return s.String() }

// LogValue keeps the secret out of structured logs.
func (s PBSTokenSecret) LogValue() slog.Value { return slog.StringValue(s.String()) }

// MarshalJSON closes the encoding/json route.
func (s PBSTokenSecret) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		TokenID string `json:"tokenid"`
	}{s.TokenID})
}

// PBSACLEntry is one entry of PBS's ACL (GET /access/acl): a role granted to a
// user, an API token or a group on a path. UGIDType is "user" or "group", and
// UGID the id: a token's full id when the entry is a token's.
type PBSACLEntry struct {
	Path      string   `json:"path"`
	UGID      string   `json:"ugid"`
	UGIDType  string   `json:"ugid_type"`
	RoleID    string   `json:"roleid"`
	Propagate FlexBool `json:"propagate"`
}

// PBSRole is one of PBS's built-in roles with its privileges.
type PBSRole struct {
	RoleID  string   `json:"roleid"`
	Comment string   `json:"comment,omitempty"`
	Privs   []string `json:"privs"`
}

// PBSTFAEntry is one second factor of a user, described, never with its secret.
type PBSTFAEntry struct {
	Type        string    `json:"type"`
	ID          string    `json:"id"`
	Description string    `json:"description"`
	Created     int64     `json:"created"`
	Enable      *FlexBool `json:"enable,omitempty"`
}

// PBSTFAUser is one user's second factors (GET /access/tfa).
type PBSTFAUser struct {
	UserID         string        `json:"userid"`
	Entries        []PBSTFAEntry `json:"entries"`
	TOTPLocked     FlexBool      `json:"totp-locked,omitempty"`
	TFALockedUntil *int64        `json:"tfa-locked-until,omitempty"`
}
