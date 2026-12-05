package proxmox

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
)

func (c *Client) GetACMEAccounts(ctx context.Context) ([]ACMEAccount, error) {
	var accounts []ACMEAccount
	if err := c.do(ctx, "/cluster/acme/account", &accounts); err != nil {
		return nil, fmt.Errorf("get ACME accounts: %w", err)
	}
	return accounts, nil
}
func (c *Client) CreateACMEAccount(ctx context.Context, params CreateACMEAccountParams) (string, error) {
	form := url.Values{}
	form.Set("contact", params.Contact)
	if params.Name != "" {
		form.Set("name", params.Name)
	}
	if params.Directory != "" {
		form.Set("directory", params.Directory)
	}
	if params.TOSUrl != "" {
		form.Set("tos_url", params.TOSUrl)
	}
	var upid string
	if err := c.doPost(ctx, "/cluster/acme/account", form, &upid); err != nil {
		return "", fmt.Errorf("create ACME account: %w", err)
	}
	return upid, nil
}
func (c *Client) GetACMEAccount(ctx context.Context, name string) (*ACMEAccount, error) {
	path := "/cluster/acme/account/" + url.PathEscape(name)
	var account ACMEAccount
	if err := c.do(ctx, path, &account); err != nil {
		return nil, fmt.Errorf("get ACME account %s: %w", name, err)
	}
	return &account, nil
}

// UpdateACMEAccount changes an account's contact, or refreshes it from the CA
// when none is given. Proxmox does either in a task (acmeupdate, acmerefresh)
// and returns its UPID.
func (c *Client) UpdateACMEAccount(ctx context.Context, name string, params UpdateACMEAccountParams) (string, error) {
	form := url.Values{}
	if params.Contact != "" {
		form.Set("contact", params.Contact)
	}
	path := "/cluster/acme/account/" + url.PathEscape(name)
	var upid optionalUPID
	if err := c.doPut(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("update ACME account %s: %w", name, err)
	}
	return string(upid), nil
}

// DeleteACMEAccount deactivates an account with the CA. Proxmox does it in a
// task (acmedeactivate) and returns its UPID.
func (c *Client) DeleteACMEAccount(ctx context.Context, name string) (string, error) {
	path := "/cluster/acme/account/" + url.PathEscape(name)
	var upid optionalUPID
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("delete ACME account %s: %w", name, err)
	}
	return string(upid), nil
}
func (c *Client) GetACMEPlugins(ctx context.Context) ([]ACMEPlugin, error) {
	var plugins []ACMEPlugin
	if err := c.do(ctx, "/cluster/acme/plugins", &plugins); err != nil {
		return nil, fmt.Errorf("get ACME plugins: %w", err)
	}
	return plugins, nil
}
func (c *Client) CreateACMEPlugin(ctx context.Context, params CreateACMEPluginParams) error {
	form := url.Values{}
	form.Set("id", params.ID)
	form.Set("type", params.Type)
	if params.API != "" {
		form.Set("api", params.API)
	}
	if params.Data != "" {
		form.Set("data", base64.StdEncoding.EncodeToString([]byte(params.Data)))
	}
	if params.ValidationDelay != nil {
		form.Set("validation-delay", fmt.Sprintf("%d", *params.ValidationDelay))
	}
	if params.Disable != nil {
		form.Set("disable", boolToPVE(*params.Disable))
	}
	if params.Nodes != "" {
		form.Set("nodes", params.Nodes)
	}
	if err := c.doPost(ctx, "/cluster/acme/plugins", form, nil); err != nil {
		return fmt.Errorf("create ACME plugin %s: %w", params.ID, err)
	}
	return nil
}

// ValidateACMEPluginUpdate refuses a key both sent and named in delete: Proxmox
// clears before it sets, so the request would contradict itself.
func ValidateACMEPluginUpdate(params UpdateACMEPluginParams) error {
	for _, k := range params.Delete {
		if (k == "api" && params.API != "") || (k == "data" && params.Data != "") ||
			(k == "validation-delay" && params.ValidationDelay != nil) ||
			(k == "disable" && params.Disable != nil) || (k == "nodes" && params.Nodes != "") {
			return fmt.Errorf("%w: %s is both set and deleted", ErrInvalidInput, k)
		}
	}
	return nil
}

func (c *Client) UpdateACMEPlugin(ctx context.Context, id string, params UpdateACMEPluginParams) error {
	if err := ValidateACMEPluginUpdate(params); err != nil {
		return err
	}
	form := url.Values{}
	if params.API != "" {
		form.Set("api", params.API)
	}
	if params.Data != "" {
		form.Set("data", base64.StdEncoding.EncodeToString([]byte(params.Data)))
	}
	if params.ValidationDelay != nil {
		form.Set("validation-delay", fmt.Sprintf("%d", *params.ValidationDelay))
	}
	if params.Disable != nil {
		form.Set("disable", boolToPVE(*params.Disable))
	}
	if params.Nodes != "" {
		form.Set("nodes", params.Nodes)
	}
	if len(params.Delete) > 0 {
		form.Set("delete", strings.Join(params.Delete, ","))
	}
	if params.Digest != "" {
		form.Set("digest", params.Digest)
	}
	path := "/cluster/acme/plugins/" + url.PathEscape(id)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update ACME plugin %s: %w", id, err)
	}
	return nil
}
func (c *Client) DeleteACMEPlugin(ctx context.Context, id string) error {
	path := "/cluster/acme/plugins/" + url.PathEscape(id)
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete ACME plugin %s: %w", id, err)
	}
	return nil
}
func (c *Client) GetACMEDirectories(ctx context.Context) ([]ACMEDirectory, error) {
	var dirs []ACMEDirectory
	if err := c.do(ctx, "/cluster/acme/directories", &dirs); err != nil {
		return nil, fmt.Errorf("get ACME directories: %w", err)
	}
	return dirs, nil
}

// DeletableACMEPluginKeys are the options a plugin update may clear: the optional
// keys of Proxmox's plugin schema (pve-manager API2/ACMEPlugin.pm update_plugin
// refuses another as "no such option", a required one as "unable to delete").
// Proxmox clears them before it sets the rest.
var DeletableACMEPluginKeys = []string{"api", "data", "disable", "nodes", "validation-delay"}

// GetACMETOS returns the terms-of-service URL of directory, or of Proxmox's
// default directory (Let's Encrypt) when directory is empty.
func (c *Client) GetACMETOS(ctx context.Context, directory string) (string, error) {
	path := "/cluster/acme/tos"
	if directory != "" {
		path += "?" + url.Values{"directory": {directory}}.Encode()
	}
	var tos string
	if err := c.do(ctx, path, &tos); err != nil {
		return "", fmt.Errorf("get ACME TOS: %w", err)
	}
	return tos, nil
}
func (c *Client) GetACMEChallengeSchema(ctx context.Context) ([]ACMEChallengeSchema, error) {
	var schemas []ACMEChallengeSchema
	if err := c.do(ctx, "/cluster/acme/challenge-schema", &schemas); err != nil {
		return nil, fmt.Errorf("get ACME challenge schema: %w", err)
	}
	return schemas, nil
}
