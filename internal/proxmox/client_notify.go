package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"slices"
)

// NotifyClient is Proxmox's notification API (proxmox-notify) under one base
// path: /cluster/notifications on a PVE cluster. A Proxmox Backup Server serves
// the same API from its own base, and builds one from its own client.
type NotifyClient struct {
	a    *apiClient
	base string
}

// Notifications is the cluster's notification API, Proxmox VE 8.1 and later: an
// older cluster answers every call with a 501.
func (c *Client) Notifications() *NotifyClient {
	return &NotifyClient{a: c.apiClient, base: "/cluster/notifications"}
}

func notifyEndpointPath(base, endpointType, name string) (string, error) {
	if !slices.Contains(NotifyEndpointTypes, endpointType) {
		return "", fmt.Errorf("%w: notification endpoint type %q", ErrInvalidInput, endpointType)
	}
	if err := validatePathSegment("notification endpoint name", name); err != nil {
		return "", err
	}
	return base + "/endpoints/" + endpointType + "/" + url.PathEscape(name), nil
}

func notifyMatcherPath(base, name string) (string, error) {
	if err := validatePathSegment("notification matcher name", name); err != nil {
		return "", err
	}
	return base + "/matchers/" + url.PathEscape(name), nil
}

// Targets lists every endpoint, of any kind.
func (n *NotifyClient) Targets(ctx context.Context) ([]NotifyTarget, error) {
	var targets []NotifyTarget
	if err := n.a.do(ctx, n.base+"/targets", &targets); err != nil {
		return nil, fmt.Errorf("list notification targets: %w", err)
	}
	return targets, nil
}

// Matchers lists the matchers, without a digest.
func (n *NotifyClient) Matchers(ctx context.Context) ([]NotifyMatcher, error) {
	var matchers []NotifyMatcher
	if err := n.a.do(ctx, n.base+"/matchers", &matchers); err != nil {
		return nil, fmt.Errorf("list notification matchers: %w", err)
	}
	return matchers, nil
}

// MatcherFields lists the metadata fields a matcher can match on.
func (n *NotifyClient) MatcherFields(ctx context.Context) ([]NotifyMatcherField, error) {
	var fields []NotifyMatcherField
	if err := n.a.do(ctx, n.base+"/matcher-fields", &fields); err != nil {
		return nil, fmt.Errorf("list notification matcher fields: %w", err)
	}
	return fields, nil
}

// MatcherFieldValues lists the values Proxmox knows for those fields.
func (n *NotifyClient) MatcherFieldValues(ctx context.Context) ([]NotifyMatcherFieldValue, error) {
	var values []NotifyMatcherFieldValue
	if err := n.a.do(ctx, n.base+"/matcher-field-values", &values); err != nil {
		return nil, fmt.Errorf("list notification matcher field values: %w", err)
	}
	return values, nil
}

// Endpoint reads one endpoint, with its digest. Type is the one the URL names;
// the answer does not carry it.
func (n *NotifyClient) Endpoint(ctx context.Context, endpointType, name string) (*NotifyEndpoint, error) {
	path, err := notifyEndpointPath(n.base, endpointType, name)
	if err != nil {
		return nil, err
	}
	var endpoint NotifyEndpoint
	digest, err := n.a.doWithDigest(ctx, path, &endpoint)
	if err != nil {
		return nil, fmt.Errorf("get notification endpoint %s: %w", name, err)
	}
	// A Proxmox Backup Server sends the digest beside data; Proxmox VE inside it.
	if digest != "" {
		endpoint.Digest = digest
	}
	endpoint.Type = endpointType
	return &endpoint, nil
}

// Matcher reads one matcher, with its digest. migrate asks Proxmox to answer a
// matcher built of match-* options as the equivalent expression; the parameter is
// sent only then, as a Proxmox before 9.2.26 does not know it.
func (n *NotifyClient) Matcher(ctx context.Context, name string, migrate bool) (*NotifyMatcher, error) {
	path, err := notifyMatcherPath(n.base, name)
	if err != nil {
		return nil, err
	}
	if migrate {
		path += "?" + url.Values{"migrate-to-expression": {"1"}}.Encode()
	}
	var matcher NotifyMatcher
	digest, err := n.a.doWithDigest(ctx, path, &matcher)
	if err != nil {
		return nil, fmt.Errorf("get notification matcher %s: %w", name, err)
	}
	if digest != "" {
		matcher.Digest = digest
	}
	return &matcher, nil
}

// CreateEndpoint creates an endpoint of the params' kind.
func (n *NotifyClient) CreateEndpoint(ctx context.Context, name string, params NotifyEndpointParams) error {
	if err := validatePathSegment("notification endpoint name", name); err != nil {
		return err
	}
	if !slices.Contains(NotifyEndpointTypes, params.EndpointType()) {
		return fmt.Errorf("%w: notification endpoint type %q", ErrInvalidInput, params.EndpointType())
	}
	if err := n.a.doPost(ctx, n.base+"/endpoints/"+params.EndpointType(), params.Form(name, false), nil); err != nil {
		return fmt.Errorf("create notification endpoint %s: %w", name, err)
	}
	return nil
}

// UpdateEndpoint changes the endpoint, sending only what params sets.
func (n *NotifyClient) UpdateEndpoint(ctx context.Context, name string, params NotifyEndpointParams) error {
	path, err := notifyEndpointPath(n.base, params.EndpointType(), name)
	if err != nil {
		return err
	}
	if err := n.a.doPut(ctx, path, params.Form(name, true), nil); err != nil {
		return fmt.Errorf("update notification endpoint %s: %w", name, err)
	}
	return nil
}

// DeleteEndpoint removes an endpoint; Proxmox resets a modified builtin one
// instead, and refuses to delete a builtin.
func (n *NotifyClient) DeleteEndpoint(ctx context.Context, endpointType, name string) error {
	path, err := notifyEndpointPath(n.base, endpointType, name)
	if err != nil {
		return err
	}
	if err := n.a.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete notification endpoint %s: %w", name, err)
	}
	return nil
}

// CreateMatcher creates a matcher.
func (n *NotifyClient) CreateMatcher(ctx context.Context, name string, params NotifyMatcherParams) error {
	if err := validatePathSegment("notification matcher name", name); err != nil {
		return err
	}
	if err := n.a.doPost(ctx, n.base+"/matchers", params.Form(name, false), nil); err != nil {
		return fmt.Errorf("create notification matcher %s: %w", name, err)
	}
	return nil
}

// UpdateMatcher changes a matcher, sending only what params sets.
func (n *NotifyClient) UpdateMatcher(ctx context.Context, name string, params NotifyMatcherParams) error {
	path, err := notifyMatcherPath(n.base, name)
	if err != nil {
		return err
	}
	if err := n.a.doPut(ctx, path, params.Form(name, true), nil); err != nil {
		return fmt.Errorf("update notification matcher %s: %w", name, err)
	}
	return nil
}

// DeleteMatcher removes a matcher.
func (n *NotifyClient) DeleteMatcher(ctx context.Context, name string) error {
	path, err := notifyMatcherPath(n.base, name)
	if err != nil {
		return err
	}
	if err := n.a.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete notification matcher %s: %w", name, err)
	}
	return nil
}

// TestTarget sends a test notification to the target.
func (n *NotifyClient) TestTarget(ctx context.Context, name string) error {
	if err := validatePathSegment("notification target name", name); err != nil {
		return err
	}
	path := n.base + "/targets/" + url.PathEscape(name) + "/test"
	if err := n.a.doPost(ctx, path, nil, nil); err != nil {
		return fmt.Errorf("test notification target %s: %w", name, err)
	}
	return nil
}
