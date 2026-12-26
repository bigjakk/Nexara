package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// supportCheckTimeout bounds each connection check. They run side by side, so it bounds
// them all.
const supportCheckTimeout = 8 * time.Second

type supportTask struct {
	Location    string     `json:"location"` // the cluster's name, or the PBS server's
	Node        string     `json:"node"`
	Type        string     `json:"type"`
	Description string     `json:"description"`
	VMID        *int32     `json:"vmid,omitempty"`
	ExitStatus  string     `json:"exit_status"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	UPID        string     `json:"upid"`
	Source      string     `json:"source"`
}

func (h *SupportHandler) failedTasks(ctx context.Context, since time.Time) (any, error) {
	rows, err := h.Queries.ListFailedTasksSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("list the failed tasks: %w", err)
	}
	tasks := make([]supportTask, len(rows))
	for i, r := range rows {
		tasks[i] = supportTask{Location: r.Location, Node: r.Node, Type: r.TaskType, Description: redact.Text(r.Description),
			ExitStatus: redact.Text(r.ExitStatus), StartedAt: r.StartedAt, FinishedAt: timeOrNull(r.FinishedAt), UPID: r.Upid, Source: r.Source}
		if r.Vmid.Valid {
			tasks[i].VMID = &r.Vmid.Int32
		}
	}
	return map[string]any{"tasks": tasks}, nil
}

func timeOrNull(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// supportCheck is one connection tried now.
type supportCheck struct {
	Name      string `json:"name,omitempty"`
	Address   string `json:"address"`
	Reachable bool   `json:"reachable"`
	// AnsweredBy is the member that answered in place of a cluster's own address.
	AnsweredBy string `json:"answered_by,omitempty"`
	Version    string `json:"version,omitempty"`
	Millis     int64  `json:"answered_in_ms"`
	Error      string `json:"error,omitempty"`
}

func (s *supportCheck) run(ctx context.Context, try func(context.Context) (version string, err error)) {
	ctx, cancel := context.WithTimeout(ctx, supportCheckTimeout)
	defer cancel()
	defer func() { // no recover above a goroutine of its own: a panic would end the process
		if r := recover(); r != nil {
			slog.Error("support bundle: a connection check panicked", "panic", r)
			s.Error = "the check failed inside Nexara; the server log has it"
		}
	}()
	start := time.Now()
	version, err := try(ctx)
	s.Millis = time.Since(start).Milliseconds()
	if err != nil {
		s.Error = redact.Text(err.Error())
		return
	}
	s.Reachable, s.Version = true, version
}

type supportNode struct {
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	PVEVersion string    `json:"pve_version"`
	LastSeenAt time.Time `json:"last_seen_at"`
	Guests     int64     `json:"guests"` // with the timings in the log: how much there is to read
}

type supportCluster struct {
	supportCheck
	Active bool                  `json:"active"` // an inactive cluster is not checked
	Nodes  []supportNode         `json:"nodes"`
	Issues []healthIssueResponse `json:"issues"`
}

// supportPolled is a server the collector polls on its own schedule, as it last found it.
type supportPolled struct {
	Name      string     `json:"name"`
	Address   string     `json:"address"`
	Enabled   bool       `json:"enabled"`
	Version   string     `json:"version"`
	LastRead  *time.Time `json:"last_read_at"`
	LastError string     `json:"last_error"`
}

type supportConnections struct {
	Database struct {
		supportCheck
		Versions any   `json:"versions"`
		InUse    int32 `json:"connections_in_use"`
		Max      int32 `json:"connections_max"`
	} `json:"database"`
	Redis supportCheck `json:"redis"`
	// BackgroundRoles is who collects and who runs the schedules: a heartbeat over 30
	// seconds old means nobody does.
	BackgroundRoles []db.ListLeaderHeartbeatsRow `json:"background_roles"`
	Clusters        []supportCluster             `json:"clusters"`
	PBSServers      []supportCheck               `json:"pbs_servers"`
	VeeamServers    []supportPolled              `json:"veeam_servers"`
	NUTServers      []supportPolled              `json:"nut_servers"`
}

// connections reads what Nexara recorded of everything it talks to, and asks Redis, each
// active cluster and each PBS server for an answer now: neither a cluster nor a PBS server
// has its last error on record. cache is nil only in tests.
func (h *SupportHandler) connections(ctx context.Context, cache *proxmox.ClientCache) (any, error) {
	clusters, errClusters := h.Queries.ListClusters(ctx)
	nodes, errNodes := h.Queries.ListNodeConnections(ctx)
	pbs, errPBS := h.Queries.ListPBSServers(ctx)
	veeam, errVeeam := h.Queries.ListVeeamServers(ctx)
	nut, errNUT := h.Queries.ListNutServers(ctx)
	roles, errRoles := h.Queries.ListLeaderHeartbeats(ctx)
	if err := errors.Join(errClusters, errNodes, errPBS, errVeeam, errNUT, errRoles); err != nil {
		return nil, fmt.Errorf("list the connections: %w", err)
	}
	issues := buildAllClusterIssues(ctx, h.Queries)

	out := supportConnections{BackgroundRoles: roles, Clusters: make([]supportCluster, len(clusters)), PBSServers: make([]supportCheck, len(pbs)),
		VeeamServers: make([]supportPolled, len(veeam)), NUTServers: make([]supportPolled, len(nut))}
	for i, s := range veeam {
		out.VeeamServers[i] = supportPolled{Name: s.Name, Address: redact.URLs(s.BaseUrl), Enabled: s.Enabled, Version: s.ProductVersion,
			LastRead: timeOrNull(s.LastSyncAt), LastError: redact.Text(s.LastSyncError)}
	}
	for i, s := range nut {
		out.NUTServers[i] = supportPolled{Name: s.Name, Address: net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port))), Enabled: s.Enabled,
			Version: s.NutVersion, LastRead: timeOrNull(s.LastPollAt), LastError: redact.Text(s.LastPollError)}
	}

	var checks sync.WaitGroup
	check := func(s *supportCheck, try func(context.Context) (string, error)) {
		checks.Go(func() { s.run(ctx, try) })
	}
	for i, row := range clusters {
		cl := &out.Clusters[i]
		*cl = supportCluster{supportCheck: supportCheck{Name: row.Name, Address: redact.URLs(row.ApiUrl)},
			Active: row.IsActive, Nodes: []supportNode{}, Issues: append([]healthIssueResponse{}, issues[row.ID]...)}
		for _, n := range nodes {
			if n.ClusterID == row.ID {
				cl.Nodes = append(cl.Nodes, supportNode{Name: n.Name, Status: n.Status, PVEVersion: n.PveVersion, LastSeenAt: n.LastSeenAt, Guests: n.Guests})
			}
		}
		if row.IsActive && cache != nil {
			check(&cl.supportCheck, func(ctx context.Context) (string, error) {
				client, err := cache.Get(ctx, row.ID)
				if err != nil {
					return "", err
				}
				v, err := client.GetVersion(ctx)
				if err != nil {
					return "", err
				}
				if at := client.Endpoint(); at != strings.TrimRight(row.ApiUrl, "/") {
					cl.AnsweredBy = redact.URLs(at)
				}
				return v.Version, nil
			})
		}
	}
	for i, row := range pbs {
		out.PBSServers[i] = supportCheck{Name: row.Name, Address: redact.URLs(row.ApiUrl)}
		if cache != nil {
			check(&out.PBSServers[i], func(ctx context.Context) (string, error) {
				client, err := cache.GetPBS(ctx, row.ID)
				if err != nil {
					return "", err
				}
				v, err := client.GetVersion(ctx)
				if err != nil {
					return "", err
				}
				return v.Full(), nil
			})
		}
	}
	if h.Redis != nil {
		out.Redis.Address = h.Redis.Options().Addr
		check(&out.Redis, func(ctx context.Context) (string, error) { return "", h.Redis.Ping(ctx).Err() })
	} else {
		out.Redis.Error = "REDIS_URL is not set or cannot be read"
	}
	if h.Pool != nil {
		// From the pool's parsed configuration: DATABASE_URL itself holds the password.
		conn, stat := h.Pool.Config().ConnConfig, h.Pool.Stat()
		out.Database.Address = net.JoinHostPort(conn.Host, strconv.Itoa(int(conn.Port))) + "/" + conn.Database
		out.Database.InUse, out.Database.Max = stat.AcquiredConns(), stat.MaxConns()
		check(&out.Database.supportCheck, func(ctx context.Context) (string, error) {
			v, err := h.Versions(ctx)
			out.Database.Versions = v
			return "", err
		})
	}
	checks.Wait()
	return out, nil
}

// storedSettings is the install-wide settings kept in the database. A key with an endpoint
// of its own shows its value only to a caller that endpoint would show it to; one this
// version does not know says only that it is set, since the generic settings routes store
// whatever an administrator sends.
func (h *SupportHandler) storedSettings(ctx context.Context, shows []DownloadCheck) (map[string]any, error) {
	rows, err := h.Queries.ListGlobalSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the settings: %w", err)
	}
	out := make(map[string]any, len(rows))
	for _, r := range rows {
		owner, reserved := reservedSettingOwner("global", r.Key)
		if !reserved {
			out[r.Key] = redact.Set
			if strings.HasPrefix(r.Key, "branding.") {
				out[r.Key] = maskedJSON(r.Value)
			}
			continue
		}
		if !slices.Contains(shows, DownloadCheck{Action: owner.Action, Resource: owner.Resource}) {
			out[r.Key] = "(needs " + owner.Action + ":" + owner.Resource + ")"
			continue
		}
		out[r.Key] = maskedJSON(r.Value)
	}
	return out, nil
}

// maskedJSON is a stored value with the secrets in it masked.
func maskedJSON(raw json.RawMessage) any {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return redact.Set
	}
	var mask func(name string, v any) any
	mask = func(name string, v any) any {
		switch t := v.(type) {
		case string:
			if t != "" && redact.NamesSecret(name) {
				return redact.Set
			}
			return redact.Text(t)
		case map[string]any:
			for k, e := range t {
				t[k] = mask(k, e)
			}
		case []any:
			for i, e := range t {
				t[i] = mask(name, e)
			}
		}
		return v
	}
	return mask("", v)
}
