package proxmox

// The realm configuration of a PBS server (proxmox-backup src/api2/config/access):
// all of it lives in domains.cfg, which also holds OpenID client keys.

// PBS's realm kinds, as the config routes name them.
const (
	PBSRealmPAM    = "pam"
	PBSRealmPBS    = "pbs"
	PBSRealmOpenID = "openid"
	PBSRealmLDAP   = "ldap"
	PBSRealmAD     = "ad"
)

// PBSSimpleRealm is the pam or pbs realm: a comment and whether it is the
// default of the login (PamRealmConfig, PbsRealmConfig).
type PBSSimpleRealm struct {
	Realm   string   `json:"realm"`
	Type    string   `json:"type"`
	Comment string   `json:"comment,omitempty"`
	Default FlexBool `json:"default,omitempty"`
}

// PBSOpenIDRealm is an OpenID Connect realm as a read answers it. The client key
// is never part of it: PBS answers the key in the clear, and Nexara says only
// whether one is set.
type PBSOpenIDRealm struct {
	Realm         string   `json:"realm"`
	IssuerURL     string   `json:"issuer-url"`
	ClientID      string   `json:"client-id"`
	ClientKeySet  bool     `json:"client-key-set"`
	Autocreate    FlexBool `json:"autocreate,omitempty"`
	UsernameClaim string   `json:"username-claim,omitempty"`
	Scopes        string   `json:"scopes,omitempty"`
	Prompt        string   `json:"prompt,omitempty"`
	ACRValues     string   `json:"acr-values,omitempty"`
	Audiences     string   `json:"audiences,omitempty"`
	Comment       string   `json:"comment,omitempty"`
	Default       FlexBool `json:"default,omitempty"`
}

// pbsOpenIDRealmWire is PBS's OpenIdRealmConfig as it arrives, client key
// included. It never leaves this package.
type pbsOpenIDRealmWire struct {
	PBSOpenIDRealm
	ClientKey string `json:"client-key"`
}

func (w pbsOpenIDRealmWire) realm() PBSOpenIDRealm {
	out := w.PBSOpenIDRealm
	out.ClientKeySet = w.ClientKey != ""
	return out
}

// PBSLDAPRealm is an LDAP or Active Directory realm (LdapRealmConfig,
// AdRealmConfig). The bind password is stored outside domains.cfg and PBS never
// answers it. UserAttr is LDAP's alone.
type PBSLDAPRealm struct {
	Realm              string   `json:"realm"`
	Type               string   `json:"type"`
	Server1            string   `json:"server1"`
	Server2            string   `json:"server2,omitempty"`
	Port               FlexInt  `json:"port,omitempty"`
	Mode               string   `json:"mode,omitempty"`
	Verify             FlexBool `json:"verify,omitempty"`
	CAPath             string   `json:"capath,omitempty"`
	BaseDN             string   `json:"base-dn,omitempty"`
	BindDN             string   `json:"bind-dn,omitempty"`
	UserAttr           string   `json:"user-attr,omitempty"`
	Filter             string   `json:"filter,omitempty"`
	UserClasses        string   `json:"user-classes,omitempty"`
	SyncAttributes     string   `json:"sync-attributes,omitempty"`
	SyncDefaultOptions string   `json:"sync-defaults-options,omitempty"`
	Comment            string   `json:"comment,omitempty"`
	Default            FlexBool `json:"default,omitempty"`
}
