package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

// UploadNodeCertificateParams is the body of POST /nodes/{node}/certificates/custom
// (PVE/API2/Certificates.pm upload_custom_cert).
//
// Key is the node's private key. It is request-only: it is sent as the form key
// "key", which requestSecrets scrubs from every error text (extraSecretFormKeys),
// and nothing here stores or returns it. It may be empty when the node already
// holds a key, which Proxmox checks itself.
type UploadNodeCertificateParams struct {
	Certificates string
	Key          string
	Force        bool
	Restart      bool
}

// UploadNodeCertificate installs a custom certificate chain (and key) as the
// certificate the node's pveproxy serves, and answers the certificate's info.
// Restart reloads pveproxy, so the fingerprint the node serves changes at once.
func (c *Client) UploadNodeCertificate(ctx context.Context, node string, p UploadNodeCertificateParams) (*NodeCertificate, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if p.Certificates == "" {
		return nil, errors.New("upload node certificate: certificates is empty")
	}
	form := url.Values{}
	form.Set("certificates", p.Certificates)
	if p.Key != "" {
		form.Set("key", p.Key)
	}
	if p.Force {
		form.Set("force", "1")
	}
	if p.Restart {
		form.Set("restart", "1")
	}
	// Over pveproxy's post limit: refused here with byte counts only, which
	// never repeat the key.
	if err := checkRequestSize(form); err != nil {
		return nil, fmt.Errorf("upload custom certificate for node %s: %w", node, err)
	}
	var info NodeCertificate
	if err := c.doPost(ctx, "/nodes/"+url.PathEscape(node)+"/certificates/custom", form, &info); err != nil {
		return nil, fmt.Errorf("upload custom certificate for node %s: %w", node, err)
	}
	return &info, nil
}

// DeleteNodeCertificate removes the node's custom certificate and key, so it
// serves its own self-signed certificate again once pveproxy reloads.
func (c *Client) DeleteNodeCertificate(ctx context.Context, node string, restart bool) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	path := "/nodes/" + url.PathEscape(node) + "/certificates/custom"
	if restart {
		path += "?restart=1"
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete custom certificate of node %s: %w", node, err)
	}
	return nil
}
