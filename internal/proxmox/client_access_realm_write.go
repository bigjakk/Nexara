package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// AccessDomainEdit is a realm as a write reads it first: the realm without its
// secrets, the raw digest of domains.cfg, and what the credential gate needs to know
// of the secrets themselves. Proxmox answers a holder of Realm.Allocate (which every
// realm write needs) with the realm's section as stored, the OpenID client key and the
// Yubico API key in it; this keeps the presence of the first and the second one's
// value, for the handler to carry into a save, and never serializes either.
type AccessDomainEdit struct {
	Detail AccessDomainDetail
	// Digest is Proxmox's own digest of domains.cfg, a file holding those secrets:
	// the caller turns it into a save token and never hands it out.
	Digest string
	// ClientKeySet is whether an OpenID realm has a client key.
	ClientKeySet bool
	// TFAKey is the Yubico API key of the realm's second factor, "" when it has none.
	TFAKey string `json:"-"`
}

// GetAccessDomainForEdit reads one realm for the save that follows: see AccessDomainEdit.
func (c *Client) GetAccessDomainForEdit(ctx context.Context, realm string) (*AccessDomainEdit, error) {
	if err := validateRealm(realm); err != nil {
		return nil, err
	}
	var raw struct {
		AccessDomainDetail
		ClientKey string `json:"client-key"`
		Digest    string `json:"digest"`
	}
	if err := c.do(ctx, "/access/domains/"+url.PathEscape(realm), &raw); err != nil {
		return nil, fmt.Errorf("get access domain %s: %w", realm, err)
	}
	edit := &AccessDomainEdit{
		Detail:       raw.AccessDomainDetail,
		Digest:       raw.Digest,
		ClientKeySet: raw.ClientKey != "",
		TFAKey:       RealmTFAKey(raw.TFA),
	}
	edit.Detail.Realm = realm
	edit.Detail.TFAOptions = realmTFAOptions(raw.TFA)
	edit.Detail.TFA = RealmTFAType(raw.TFA)
	return edit, nil
}

// RealmTFAKey is the Yubico API key inside a realm's tfa property string, "" when it
// names none.
func RealmTFAKey(tfa string) string {
	if keys := RealmTFAKeys(tfa); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// RealmTFAKeys is every key= value of a tfa property string, for a scrub that must
// not miss one of a repeated key.
func RealmTFAKeys(tfa string) []string {
	var keys []string
	for part := range strings.SplitSeq(tfa, ",") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(part), "key="); ok {
			keys = append(keys, value)
		}
	}
	return keys
}

// CreateAccessDomain adds a realm (POST /access/domains). form holds Proxmox's own
// keys: realm, type, the type's settings, password, client-key, tfa, check-connection.
func (c *Client) CreateAccessDomain(ctx context.Context, form url.Values) error {
	if err := validateRealm(form.Get("realm")); err != nil {
		return err
	}
	if err := c.doPost(ctx, "/access/domains", form, nil); err != nil {
		return fmt.Errorf("create access domain %s: %w", form.Get("realm"), err)
	}
	return nil
}

// UpdateAccessDomain changes a realm (PUT /access/domains/{realm}). form holds the
// keys that moved, delete (comma-joined) and the file's digest; a key both set and
// deleted is refused here, since Proxmox deletes first and then merges the rest.
func (c *Client) UpdateAccessDomain(ctx context.Context, realm string, form url.Values) error {
	if err := validateRealm(realm); err != nil {
		return err
	}
	for key := range strings.SplitSeq(form.Get("delete"), ",") {
		if key != "" && form.Has(key) {
			return fmt.Errorf("%w: %s is both set and deleted", ErrInvalidInput, key)
		}
	}
	if err := c.doPut(ctx, "/access/domains/"+url.PathEscape(realm), form, nil); err != nil {
		return fmt.Errorf("update access domain %s: %w", realm, err)
	}
	return nil
}

// DeleteAccessDomain removes a realm (DELETE /access/domains/{realm}).
func (c *Client) DeleteAccessDomain(ctx context.Context, realm string) error {
	if err := validateRealm(realm); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/access/domains/"+url.PathEscape(realm), nil); err != nil {
		return fmt.Errorf("delete access domain %s: %w", realm, err)
	}
	return nil
}
