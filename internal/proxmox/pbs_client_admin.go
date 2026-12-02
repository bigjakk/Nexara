package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"slices"
)

// The PBS server's own administration: services, logs, the clock and apt. Every
// call is on "localhost", the one node a PBS has (src/api2/node/mod.rs).

// pbsNode is the node segment every PBS node route takes.
const pbsNode = "/nodes/localhost"

// PBSServiceCommands are the commands POST /nodes/localhost/services/{service}/{cmd}
// accepts (src/api2/node/services.rs).
var PBSServiceCommands = []string{"start", "stop", "restart", "reload"}

// PBSServices are the services PBS lists and its GUI offers actions on
// (src/api2/node/services.rs SERVICE_NAME_LIST). PBS runs systemctl on whatever
// unit it is given, so a service outside the list is refused here.
var PBSServices = []string{
	"proxmox-backup", "proxmox-backup-proxy", "sshd", "systemd-journald", "cron", "postfix", "chrony",
}

// GetServices reads GET /nodes/localhost/services: PBS's own services with
// their state, in the shape Proxmox VE's service list has (service, name, desc,
// state, unit-state). It needs Sys.Audit on /system/services.
func (c *PBSClient) GetServices(ctx context.Context) ([]NodeService, error) {
	var services []NodeService
	if err := c.do(ctx, pbsNode+"/services", &services); err != nil {
		return nil, fmt.Errorf("get PBS services: %w", err)
	}
	return services, nil
}

// RunServiceCommand starts, stops, restarts or reloads one service and returns
// the task's UPID: PBS runs the systemctl call as a worker (srvstart, srvstop,
// srvrestart or srvreload). It needs Sys.Modify on /system/services/{service}.
func (c *PBSClient) RunServiceCommand(ctx context.Context, service, cmd string) (string, error) {
	if err := validatePathSegment("service", service); err != nil {
		return "", err
	}
	if !slices.Contains(PBSServices, service) {
		return "", fmt.Errorf("%w: %q is not a service of a PBS server", ErrInvalidInput, service)
	}
	if !slices.Contains(PBSServiceCommands, cmd) {
		return "", fmt.Errorf("%w: %q is not a service command", ErrInvalidInput, cmd)
	}
	var upid string
	if err := c.doPost(ctx, pbsNode+"/services/"+url.PathEscape(service)+"/"+cmd, nil, &upid); err != nil {
		return "", fmt.Errorf("%s service %s: %w", cmd, service, err)
	}
	return upid, nil
}
