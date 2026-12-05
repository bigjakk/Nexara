package proxmox

import (
	"net/url"
	"strconv"
)

// AptHistoryQuery filters GET …/apt/history (pve-manager 9.2.31, and the Proxmox
// Backup Server's own); only what is set is sent. Since and Until are unix
// times, pointers because 0 is one.
type AptHistoryQuery struct {
	Limit        int
	Package      string
	Since, Until *int64
}

// Values is the query string under Proxmox's names.
func (q AptHistoryQuery) Values() url.Values {
	v := url.Values{}
	if q.Limit != 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Package != "" {
		v.Set("package", q.Package)
	}
	if q.Since != nil {
		v.Set("since", strconv.FormatInt(*q.Since, 10))
	}
	if q.Until != nil {
		v.Set("until", strconv.FormatInt(*q.Until, 10))
	}
	return v
}

// AptHistoryEntry is one apt transaction. Start-time with start-index names it
// for the terminal log and the changelogs.
type AptHistoryEntry struct {
	CommandLine string `json:"command-line,omitempty"`
	Comment     string `json:"comment,omitempty"`
	// EndTime is missing while the transaction runs and when it was interrupted.
	EndTime        *FlexInt           `json:"end-time,omitempty"`
	Error          string             `json:"error,omitempty"`
	Packages       []AptChangePackage `json:"packages"`
	RequestedBy    string             `json:"requested-by,omitempty"`
	RequestedByUID *FlexInt           `json:"requested-by-uid,omitempty"`
	// Running tells a transaction without an end time that still runs from one
	// that was interrupted; missing when that could not be checked.
	Running    *FlexBool `json:"running,omitempty"`
	StartIndex FlexInt   `json:"start-index"`
	StartTime  FlexInt   `json:"start-time"`
}
