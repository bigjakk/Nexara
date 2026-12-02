package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// pbsCertificatesPath is the one node PBS has: its certificate routes sit
// under /nodes/localhost, as its status and tasks do.
const pbsCertificatesPath = "/nodes/localhost/certificates"

// GetPBSCertificateInfo reads the certificate PBS serves. PBS asks Sys.Modify
// on /system/certificates even for this read.
func (c *PBSClient) GetPBSCertificateInfo(ctx context.Context) ([]PBSCertificateInfo, error) {
	var infos []PBSCertificateInfo
	if err := c.do(ctx, pbsCertificatesPath+"/info", &infos); err != nil {
		return nil, fmt.Errorf("get PBS certificate info: %w", err)
	}
	return infos, nil
}

// UploadPBSCertificate replaces the certificate PBS serves with a custom chain
// (PEM) and, when key is not empty, its private key; without one PBS keeps the
// key it has. PBS answers the new certificate's info after the proxy has
// reloaded, on the connection that sent it. The key is a secret: it is scrubbed
// from any error text (extraSecretFormKeys).
func (c *PBSClient) UploadPBSCertificate(ctx context.Context, certificates, key string, force bool) ([]PBSCertificateInfo, error) {
	if certificates == "" {
		return nil, fmt.Errorf("certificates are required")
	}
	form := url.Values{"certificates": {certificates}}
	if key != "" {
		form.Set("key", key)
	}
	if force {
		form.Set("force", "true")
	}
	var infos []PBSCertificateInfo
	if err := c.doPost(ctx, pbsCertificatesPath+"/custom", form, &infos); err != nil {
		return nil, fmt.Errorf("upload PBS certificate: %w", err)
	}
	return infos, nil
}

// DeletePBSCertificate removes the custom certificate; PBS generates a
// self-signed one in its place and reloads its proxy.
func (c *PBSClient) DeletePBSCertificate(ctx context.Context) error {
	if err := c.doDelete(ctx, pbsCertificatesPath+"/custom", nil); err != nil {
		return fmt.Errorf("delete PBS certificate: %w", err)
	}
	return nil
}

// OrderPBSCertificate orders a certificate through the node's ACME settings and
// returns the task's UPID. The task replaces the certificate and reloads the
// proxy, so the pin Nexara holds stops matching while it runs.
func (c *PBSClient) OrderPBSCertificate(ctx context.Context, force bool) (string, error) {
	var upid string
	if err := c.doPost(ctx, pbsCertificatesPath+"/acme/certificate", forceForm(force), &upid); err != nil {
		return "", fmt.Errorf("order PBS certificate: %w", err)
	}
	return upid, nil
}

// RenewPBSCertificate renews the ACME certificate when it is within its renewal
// window, or always with force, and returns the task's UPID. PBS refuses a
// renewal that is not due without force.
func (c *PBSClient) RenewPBSCertificate(ctx context.Context, force bool) (string, error) {
	var upid string
	if err := c.doPut(ctx, pbsCertificatesPath+"/acme/certificate", forceForm(force), &upid); err != nil {
		return "", fmt.Errorf("renew PBS certificate: %w", err)
	}
	return upid, nil
}

// forceForm is the form of a call that takes only force, which is sent only when set.
func forceForm(force bool) url.Values {
	if !force {
		return nil
	}
	return url.Values{"force": {"true"}}
}
