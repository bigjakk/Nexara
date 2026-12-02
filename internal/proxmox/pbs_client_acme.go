package proxmox

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
)

// PBS's ACME settings: accounts, challenge plugins and the node's domains
// (proxmox-backup src/api2/config/acme.rs, node/config.rs). All of them ask
// Sys.Modify on /system/certificates, a read included, except the domains,
// which are part of the node configuration (Sys.Audit and Sys.Modify on /system).

// ListPBSACMEAccounts lists the ACME accounts.
func (c *PBSClient) ListPBSACMEAccounts(ctx context.Context) ([]PBSACMEAccount, error) {
	var accounts []PBSACMEAccount
	if err := c.do(ctx, "/config/acme/account", &accounts); err != nil {
		return nil, fmt.Errorf("list PBS ACME accounts: %w", err)
	}
	return accounts, nil
}

// GetPBSACMEAccount reads one account, asking its ACME directory.
func (c *PBSClient) GetPBSACMEAccount(ctx context.Context, name string) (*PBSACMEAccountInfo, error) {
	if name == "" {
		return nil, fmt.Errorf("account name is required")
	}
	var info PBSACMEAccountInfo
	if err := c.do(ctx, "/config/acme/account/"+url.PathEscape(name), &info); err != nil {
		return nil, fmt.Errorf("get PBS ACME account %s: %w", name, err)
	}
	return &info, nil
}

// PBSACMEAccountRegistration is what registering an account sends. EABKid and
// EABHMACKey go together (PBS refuses one without the other, 3.1.3); the key is
// a secret that is scrubbed from error text and never read back.
type PBSACMEAccountRegistration struct {
	Name       string
	Contact    string
	Directory  string
	TOSURL     string
	EABKid     string
	EABHMACKey string
}

// RegisterPBSACMEAccount registers an account with its ACME directory as a task
// and returns the UPID. An empty name is PBS's "default"; an empty directory,
// its default one.
func (c *PBSClient) RegisterPBSACMEAccount(ctx context.Context, reg PBSACMEAccountRegistration) (string, error) {
	if reg.Contact == "" {
		return "", fmt.Errorf("contact is required")
	}
	form := url.Values{"contact": {reg.Contact}}
	for key, value := range map[string]string{
		"name": reg.Name, "directory": reg.Directory, "tos_url": reg.TOSURL,
		"eab_kid": reg.EABKid, "eab_hmac_key": reg.EABHMACKey,
	} {
		if value != "" {
			form.Set(key, value)
		}
	}
	var upid string
	if err := c.doPost(ctx, "/config/acme/account", form, &upid); err != nil {
		return "", fmt.Errorf("register PBS ACME account: %w", err)
	}
	return upid, nil
}

// UpdatePBSACMEAccount changes an account's contact addresses as a task and
// returns the UPID.
func (c *PBSClient) UpdatePBSACMEAccount(ctx context.Context, name, contact string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("account name is required")
	}
	form := url.Values{}
	if contact != "" {
		form.Set("contact", contact)
	}
	var upid string
	if err := c.doPut(ctx, "/config/acme/account/"+url.PathEscape(name), form, &upid); err != nil {
		return "", fmt.Errorf("update PBS ACME account %s: %w", name, err)
	}
	return upid, nil
}

// DeactivatePBSACMEAccount deactivates an account with its ACME directory and
// removes it, as a task, and returns the UPID. With force PBS removes it even
// when the directory refuses to deactivate it.
func (c *PBSClient) DeactivatePBSACMEAccount(ctx context.Context, name string, force bool) (string, error) {
	if name == "" {
		return "", fmt.Errorf("account name is required")
	}
	path := "/config/acme/account/" + url.PathEscape(name)
	if force {
		path += "?force=true"
	}
	var upid string
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("deactivate PBS ACME account %s: %w", name, err)
	}
	return upid, nil
}

// GetPBSACMETOS reads the terms of service URL of an ACME directory ("" for
// PBS's default one). The directory is fetched by PBS.
func (c *PBSClient) GetPBSACMETOS(ctx context.Context, directory string) (string, error) {
	path := "/config/acme/tos"
	if directory != "" {
		path += "?" + url.Values{"directory": {directory}}.Encode()
	}
	var tos string
	if err := c.do(ctx, path, &tos); err != nil {
		return "", fmt.Errorf("get PBS ACME terms of service: %w", err)
	}
	return tos, nil
}

// ListPBSACMEDirectories lists the ACME directories PBS knows by name.
func (c *PBSClient) ListPBSACMEDirectories(ctx context.Context) ([]PBSACMEDirectory, error) {
	var dirs []PBSACMEDirectory
	if err := c.do(ctx, "/config/acme/directories", &dirs); err != nil {
		return nil, fmt.Errorf("list PBS ACME directories: %w", err)
	}
	return dirs, nil
}

// ListPBSACMEChallengeSchemas lists the DNS challenge plugin schemas.
func (c *PBSClient) ListPBSACMEChallengeSchemas(ctx context.Context) ([]PBSACMEChallengeSchema, error) {
	var schemas []PBSACMEChallengeSchema
	if err := c.do(ctx, "/config/acme/challenge-schema", &schemas); err != nil {
		return nil, fmt.Errorf("list PBS ACME challenge schemas: %w", err)
	}
	return schemas, nil
}

// ListPBSACMEPlugins lists the challenge plugins, their credentials left out,
// and the digest of the plugin file they were read from.
func (c *PBSClient) ListPBSACMEPlugins(ctx context.Context) ([]PBSACMEPlugin, string, error) {
	var wire []pbsACMEPluginWire
	digest, err := c.doWithDigest(ctx, "/config/acme/plugins", &wire)
	if err != nil {
		return nil, "", fmt.Errorf("list PBS ACME plugins: %w", err)
	}
	plugins := make([]PBSACMEPlugin, 0, len(wire))
	for _, w := range wire {
		plugins = append(plugins, w.plugin())
	}
	return plugins, digest, nil
}

// GetPBSACMEPlugin reads one challenge plugin, its credentials left out, and
// the digest of the plugin file.
func (c *PBSClient) GetPBSACMEPlugin(ctx context.Context, id string) (*PBSACMEPlugin, string, error) {
	if id == "" {
		return nil, "", fmt.Errorf("plugin id is required")
	}
	var wire pbsACMEPluginWire
	digest, err := c.doWithDigest(ctx, "/config/acme/plugins/"+url.PathEscape(id), &wire)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS ACME plugin %s: %w", id, err)
	}
	plugin := wire.plugin()
	return &plugin, digest, nil
}

// PBSACMEPluginData is a plugin's credentials as the caller gave them, KEY=value
// lines; PBS takes them base64 encoded with padding.
func PBSACMEPluginData(data string) string {
	return base64.StdEncoding.EncodeToString([]byte(data))
}

// CreatePBSACMEPlugin adds a challenge plugin. form carries id, type, api, data
// (PBSACMEPluginData), disable and validation-delay.
func (c *PBSClient) CreatePBSACMEPlugin(ctx context.Context, form url.Values) error {
	if err := c.doPost(ctx, "/config/acme/plugins", form, nil); err != nil {
		return fmt.Errorf("create PBS ACME plugin: %w", err)
	}
	return nil
}

// UpdatePBSACMEPlugin changes a plugin: form holds what is set, the properties
// to clear as delete and the digest of the plugin file the change was made from.
// A data value replaces the whole of the plugin's data.
func (c *PBSClient) UpdatePBSACMEPlugin(ctx context.Context, id string, form url.Values) error {
	if id == "" {
		return fmt.Errorf("plugin id is required")
	}
	if err := c.doPut(ctx, "/config/acme/plugins/"+url.PathEscape(id), form, nil); err != nil {
		return fmt.Errorf("update PBS ACME plugin %s: %w", id, err)
	}
	return nil
}

// DeletePBSACMEPlugin removes a challenge plugin.
func (c *PBSClient) DeletePBSACMEPlugin(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("plugin id is required")
	}
	if err := c.doDelete(ctx, "/config/acme/plugins/"+url.PathEscape(id), nil); err != nil {
		return fmt.Errorf("delete PBS ACME plugin %s: %w", id, err)
	}
	return nil
}

// GetPBSNodeACMEConfig reads the node's ACME settings out of its configuration
// and the digest of node.cfg.
func (c *PBSClient) GetPBSNodeACMEConfig(ctx context.Context) (*PBSNodeACMEConfig, string, error) {
	var config PBSNodeACMEConfig
	digest, err := c.doWithDigest(ctx, "/nodes/localhost/config", &config)
	if err != nil {
		return nil, "", fmt.Errorf("get PBS node ACME settings: %w", err)
	}
	return &config, digest, nil
}

// UpdatePBSNodeACMEConfig changes the node's ACME settings: form holds acme and
// acmedomain0..4 to set, delete the ones to clear, and the digest of node.cfg.
func (c *PBSClient) UpdatePBSNodeACMEConfig(ctx context.Context, form url.Values) error {
	if err := c.doPut(ctx, "/nodes/localhost/config", form, nil); err != nil {
		return fmt.Errorf("update PBS node ACME settings: %w", err)
	}
	return nil
}
