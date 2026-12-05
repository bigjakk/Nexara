package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// The realm calls of a PBS client (proxmox-backup src/api2/config/access/
// {pam,pbs,openid,ldap,ad}.rs, src/api2/access/domain.rs). A read answers the
// digest of domains.cfg; a write sends it back.

const pbsRealmConfigPath = "/config/access/"

func validatePBSRealmName(realm string) error {
	return validatePathSegment("realm", realm)
}

func pbsSimpleKind(kind string) error {
	if kind != PBSRealmPAM && kind != PBSRealmPBS {
		return fmt.Errorf("%w: %q is not the pam or pbs realm", ErrInvalidInput, kind)
	}
	return nil
}

func pbsDirectoryKind(kind string) error {
	if kind != PBSRealmLDAP && kind != PBSRealmAD {
		return fmt.Errorf("%w: %q is not an ldap or ad realm", ErrInvalidInput, kind)
	}
	return nil
}

// GetSimpleRealm reads the pam or pbs realm and the digest of domains.cfg.
func (c *PBSClient) GetSimpleRealm(ctx context.Context, kind string) (*PBSSimpleRealm, string, error) {
	if err := pbsSimpleKind(kind); err != nil {
		return nil, "", err
	}
	var realm PBSSimpleRealm
	digest, err := c.doWithDigest(ctx, pbsRealmConfigPath+kind, &realm)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS %s realm: %w", kind, err)
	}
	realm.Realm, realm.Type = kind, kind
	return &realm, digest, nil
}

// UpdateSimpleRealm changes the pam or pbs realm: form holds comment, default,
// the properties to clear as delete, and the digest.
func (c *PBSClient) UpdateSimpleRealm(ctx context.Context, kind string, form url.Values) error {
	if err := pbsSimpleKind(kind); err != nil {
		return err
	}
	if err := c.doPut(ctx, pbsRealmConfigPath+kind, form, nil); err != nil {
		return fmt.Errorf("update PBS %s realm: %w", kind, err)
	}
	return nil
}

// ListOpenIDRealms lists the OpenID realms, client keys left out, and the digest
// of domains.cfg.
func (c *PBSClient) ListOpenIDRealms(ctx context.Context) ([]PBSOpenIDRealm, string, error) {
	var wire []pbsOpenIDRealmWire
	digest, err := c.doWithDigest(ctx, pbsRealmConfigPath+PBSRealmOpenID, &wire)
	if err != nil {
		return nil, "", fmt.Errorf("list PBS OpenID realms: %w", err)
	}
	out := make([]PBSOpenIDRealm, 0, len(wire))
	for _, w := range wire {
		out = append(out, w.realm())
	}
	return out, digest, nil
}

// GetOpenIDRealm reads one OpenID realm, its client key left out, and the digest.
func (c *PBSClient) GetOpenIDRealm(ctx context.Context, realm string) (*PBSOpenIDRealm, string, error) {
	if err := validatePBSRealmName(realm); err != nil {
		return nil, "", err
	}
	var wire pbsOpenIDRealmWire
	digest, err := c.doWithDigest(ctx, pbsRealmConfigPath+PBSRealmOpenID+"/"+url.PathEscape(realm), &wire)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS OpenID realm %s: %w", realm, err)
	}
	out := wire.realm()
	return &out, digest, nil
}

// CreateOpenIDRealm adds an OpenID realm; form holds realm, issuer-url, client-id
// and what else is set. The client key is a secret: it is scrubbed from error
// text (pvefield.Secret).
func (c *PBSClient) CreateOpenIDRealm(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, pbsRealmConfigPath+PBSRealmOpenID, form, nil); err != nil {
		return fmt.Errorf("create PBS OpenID realm %s: %w", form.Get("realm"), err)
	}
	return nil
}

// UpdateOpenIDRealm changes an OpenID realm: form holds what is set, the
// properties to clear as delete, and the digest.
func (c *PBSClient) UpdateOpenIDRealm(ctx context.Context, realm string, form url.Values) error {
	if err := validatePBSRealmName(realm); err != nil {
		return err
	}
	if err := c.doPut(ctx, pbsRealmConfigPath+PBSRealmOpenID+"/"+url.PathEscape(realm), form, nil); err != nil {
		return fmt.Errorf("update PBS OpenID realm %s: %w", realm, err)
	}
	return nil
}

// DeleteOpenIDRealm removes an OpenID realm; digest, when set, is that of the
// read the removal was decided from.
func (c *PBSClient) DeleteOpenIDRealm(ctx context.Context, realm, digest string) error {
	return c.deleteRealm(ctx, PBSRealmOpenID, realm, digest)
}

// ListLDAPRealms lists the realms of one directory kind (ldap or ad) and the
// digest of domains.cfg. PBS never answers a bind password.
func (c *PBSClient) ListLDAPRealms(ctx context.Context, kind string) ([]PBSLDAPRealm, string, error) {
	if err := pbsDirectoryKind(kind); err != nil {
		return nil, "", err
	}
	var realms []PBSLDAPRealm
	digest, err := c.doWithDigest(ctx, pbsRealmConfigPath+kind, &realms)
	if err != nil {
		return nil, "", fmt.Errorf("list PBS %s realms: %w", kind, err)
	}
	if realms == nil {
		realms = []PBSLDAPRealm{}
	}
	for i := range realms {
		realms[i].Type = kind
	}
	return realms, digest, nil
}

// GetLDAPRealm reads one ldap or ad realm and the digest of domains.cfg.
func (c *PBSClient) GetLDAPRealm(ctx context.Context, kind, realm string) (*PBSLDAPRealm, string, error) {
	if err := pbsDirectoryKind(kind); err != nil {
		return nil, "", err
	}
	if err := validatePBSRealmName(realm); err != nil {
		return nil, "", err
	}
	var out PBSLDAPRealm
	digest, err := c.doWithDigest(ctx, pbsRealmConfigPath+kind+"/"+url.PathEscape(realm), &out)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS %s realm %s: %w", kind, realm, err)
	}
	out.Type = kind
	return &out, digest, nil
}

// CreateLDAPRealm adds an ldap or ad realm; PBS binds to the server before it
// saves, which can take seconds on one that does not answer. The bind password
// in form is scrubbed from error text.
func (c *PBSClient) CreateLDAPRealm(ctx context.Context, kind string, form url.Values) error {
	if err := pbsDirectoryKind(kind); err != nil {
		return err
	}
	if err := c.doPost(ctx, pbsRealmConfigPath+kind, form, nil); err != nil {
		return fmt.Errorf("create PBS %s realm %s: %w", kind, form.Get("realm"), err)
	}
	return nil
}

// UpdateLDAPRealm changes an ldap or ad realm: form holds what is set, the
// properties to clear as delete (password included), and the digest.
func (c *PBSClient) UpdateLDAPRealm(ctx context.Context, kind, realm string, form url.Values) error {
	if err := pbsDirectoryKind(kind); err != nil {
		return err
	}
	if err := validatePBSRealmName(realm); err != nil {
		return err
	}
	if err := c.doPut(ctx, pbsRealmConfigPath+kind+"/"+url.PathEscape(realm), form, nil); err != nil {
		return fmt.Errorf("update PBS %s realm %s: %w", kind, realm, err)
	}
	return nil
}

// DeleteLDAPRealm removes an ldap or ad realm; digest, when set, is that of the
// read the removal was decided from.
func (c *PBSClient) DeleteLDAPRealm(ctx context.Context, kind, realm, digest string) error {
	if err := pbsDirectoryKind(kind); err != nil {
		return err
	}
	return c.deleteRealm(ctx, kind, realm, digest)
}

func (c *PBSClient) deleteRealm(ctx context.Context, kind, realm, digest string) error {
	if err := validatePBSRealmName(realm); err != nil {
		return err
	}
	path := pbsRealmConfigPath + kind + "/" + url.PathEscape(realm)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS %s realm %s: %w", kind, realm, err)
	}
	return nil
}

// SyncRealm starts a user sync of a realm as a task and returns its UPID: form
// holds dry-run, enable-new and remove-vanished, each only when set.
func (c *PBSClient) SyncRealm(ctx context.Context, realm string, form url.Values) (string, error) {
	if err := validatePBSRealmName(realm); err != nil {
		return "", err
	}
	var upid string
	if err := c.doPost(ctx, "/access/domains/"+url.PathEscape(realm)+"/sync", form, &upid); err != nil {
		return "", fmt.Errorf("sync PBS realm %s: %w", realm, err)
	}
	return upid, nil
}
