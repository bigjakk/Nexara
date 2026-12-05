package proxmox

import (
	"net/url"
	"strconv"
)

// AccessLogQuery is the filter of Proxmox's access log (pve-manager 9.3, and
// the Proxmox Backup Server's own): the page's position and size, and what a
// request has to match. A zero value, an empty string and a nil pointer are
// "not set", and Values sends only what is set: an old Proxmox refuses a key
// it does not know, and a default Nexara invented would be a filter the
// caller never asked for.
type AccessLogQuery struct {
	After, Cursor        string
	AuthID, Client       string
	Method, Path         string
	PathGroup, Search    string
	AuthIDExact          bool
	Limit                int
	MinStatus, MaxStatus int
	// Since and Until are unix times; 0 is a time, so they are pointers.
	Since, Until *int64
}

// Values is the query string under Proxmox's names.
func (q AccessLogQuery) Values() url.Values {
	v := url.Values{}
	for key, value := range map[string]string{
		"after": q.After, "cursor": q.Cursor, "auth-id": q.AuthID, "client": q.Client,
		"method": q.Method, "path": q.Path, "path-group": q.PathGroup, "search": q.Search,
	} {
		if value != "" {
			v.Set(key, value)
		}
	}
	for key, value := range map[string]int{
		"limit": q.Limit, "min-status": q.MinStatus, "max-status": q.MaxStatus,
	} {
		if value != 0 {
			v.Set(key, strconv.Itoa(value))
		}
	}
	if q.AuthIDExact {
		v.Set("auth-id-exact", "1")
	}
	if q.Since != nil {
		v.Set("since", strconv.FormatInt(*q.Since, 10))
	}
	if q.Until != nil {
		v.Set("until", strconv.FormatInt(*q.Until, 10))
	}
	return v
}

// AccessLogPage is one page of GET …/access-log, newest request first.
type AccessLogPage struct {
	// Complete: this page and the ones before it covered the whole log, without
	// a gap. With After, whether the page holds every request logged since.
	Complete FlexBool `json:"complete"`
	// DatedCopies are rotated copies named by date, which are not read but can
	// hold older requests. Only on the last page.
	DatedCopies []string         `json:"dated-copies,omitempty"`
	Entries     []AccessLogEntry `json:"entries"`
	Gaps        []AccessLogGap   `json:"gaps"`
	// HeadCursor is where the log ended when the page started, for After.
	HeadCursor     string   `json:"head-cursor,omitempty"`
	InvalidLines   FlexInt  `json:"invalid-lines"`
	NextCursor     string   `json:"next-cursor,omitempty"`
	SearchedBackTo *FlexInt `json:"searched-back-to,omitempty"`
}

// AccessLogEntry is one request. Proxmox leaves out what the log line does not
// settle, so all but the time are optional.
type AccessLogEntry struct {
	AuthID      string `json:"auth-id,omitempty"`
	Client      string `json:"client,omitempty"`
	HTTPVersion string `json:"http-version,omitempty"`
	Method      string `json:"method,omitempty"`
	// RequestLine is the raw request region, Proxmox answers it to root@pam
	// only (it includes query values), so a token never reads it.
	RequestLine string   `json:"request-line,omitempty"`
	Size        *FlexInt `json:"size,omitempty"`
	Status      *FlexInt `json:"status,omitempty"`
	Time        FlexInt  `json:"time"`
	URI         string   `json:"uri,omitempty"`
	UTCOffset   FlexInt  `json:"utc-offset"`
	// UserAgent is the Proxmox Backup Server's; Proxmox VE's log has none.
	UserAgent *string `json:"user-agent,omitempty"`
}

// AccessLogGap is a part of the log a page skipped, as it could not be read.
type AccessLogGap struct {
	End    *FlexInt `json:"end,omitempty"`
	File   string   `json:"file"`
	Reason string   `json:"reason"` // too-large, damaged
	Start  FlexInt  `json:"start"`
}
