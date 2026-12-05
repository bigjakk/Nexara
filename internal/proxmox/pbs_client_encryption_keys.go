package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// PBS's sync encryption keys (proxmox-backup src/api2/config/encryption_keys.rs,
// PBS 4.1.9). The key material is in files of its own, so the configuration's
// digest is a plain one; the only answer that carries a key is the create's.

// PBSSyncEncryptionKey is one key of GET /config/encryption-keys (pbs-api-types
// CryptKey): its metadata, never the key. ArchivedAt is nil for an active key.
type PBSSyncEncryptionKey struct {
	ID          string `json:"id"`
	Kdf         string `json:"kdf,omitempty"`
	Created     int64  `json:"created"`
	Modified    int64  `json:"modified"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Hint        string `json:"hint,omitempty"`
	ArchivedAt  *int64 `json:"archived-at,omitempty"`
}

// ListEncryptionKeys lists the keys the token may audit, and the digest of the
// configuration. Archived keys are listed only when includeArchived is set.
func (c *PBSClient) ListEncryptionKeys(ctx context.Context, includeArchived bool) ([]PBSSyncEncryptionKey, string, error) {
	path := "/config/encryption-keys"
	if includeArchived {
		path += "?" + url.Values{"include-archived": {"true"}}.Encode()
	}
	var keys []PBSSyncEncryptionKey
	digest, err := c.doWithDigest(ctx, path, &keys)
	if err != nil {
		return nil, "", fmt.Errorf("list PBS encryption keys: %w", err)
	}
	return keys, digest, nil
}

// CreateEncryptionKey makes a key, or takes key (an existing key file) when it
// is not empty, and answers the key file as PBS sent it: raw, so it round-trips
// exactly and no decode can fail with the key in its text. key is scrubbed from
// an error's text (extraSecretFormKeys).
func (c *PBSClient) CreateEncryptionKey(ctx context.Context, id, key string) (json.RawMessage, error) {
	form := url.Values{"id": {id}}
	if key != "" {
		form.Set("key", key)
	}
	var raw json.RawMessage
	if err := c.doPost(ctx, "/config/encryption-keys", form, &raw); err != nil {
		return nil, fmt.Errorf("create PBS encryption key: %w", err)
	}
	return raw, nil
}

// ToggleEncryptionKeyArchive flips a key's archived state: PBS has no "set", so
// the caller reads the state first. PBS refuses archiving a sync job's active
// key. digest, when set, is the configuration digest the caller read.
func (c *PBSClient) ToggleEncryptionKeyArchive(ctx context.Context, id, digest string) error {
	if err := validatePathSegment("encryption key id", id); err != nil {
		return err
	}
	var form url.Values
	if digest != "" {
		form = url.Values{"digest": {digest}}
	}
	if err := c.doPost(ctx, "/config/encryption-keys/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("toggle PBS encryption key %s: %w", id, err)
	}
	return nil
}

// DeleteEncryptionKey removes a key; PBS refuses one a sync job uses.
func (c *PBSClient) DeleteEncryptionKey(ctx context.Context, id, digest string) error {
	if err := validatePathSegment("encryption key id", id); err != nil {
		return err
	}
	path := "/config/encryption-keys/" + url.PathEscape(id)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS encryption key %s: %w", id, err)
	}
	return nil
}
