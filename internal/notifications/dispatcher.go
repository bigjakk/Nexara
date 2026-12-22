package notifications

import (
	"context"
	"encoding/json"
)

// AlertPayload contains all template variables for notification rendering.
type AlertPayload struct {
	// AlertID is the alert's id, the same on its firing, escalated and
	// resolved notifications; empty for a notification no alert sent.
	AlertID         string  `json:"alert_id,omitempty"`
	RuleName        string  `json:"rule_name"`
	RuleID          string  `json:"rule_id"`
	Severity        string  `json:"severity"`
	State           string  `json:"state"`
	Metric          string  `json:"metric"`
	Operator        string  `json:"operator"`
	Threshold       float64 `json:"threshold"`
	CurrentValue    float64 `json:"current_value"`
	ResourceName    string  `json:"resource_name"`
	NodeName        string  `json:"node_name"`
	ClusterID       string  `json:"cluster_id"`
	Message         string  `json:"message"`
	FiredAt         string  `json:"fired_at"`
	EscalationLevel int     `json:"escalation_level"`
	// DedupKey, when set, is the PagerDuty incident key of a notification no
	// alert sent: each CVE notice's own.
	DedupKey string `json:"dedup_key,omitempty"`
	// GuestKind is "vm" or "container" on a portal notice: who may read its dead letter depends on it.
	GuestKind string `json:"guest_kind,omitempty"`
}

// isNotice reports a notification no alert rule raised (a CVE or portal notice, a rolling update's):
// it has no condition, value or state to show, and its message says it all.
func (p AlertPayload) isNotice() bool { return p.RuleID == "" }

// MetricCVEActionRequired is the metric a CVE notice's payload carries.
const MetricCVEActionRequired = "cve_action_required"

// MetricPortalRestoreAttention and MetricPortalMachineReview are the metrics a portal notice's
// payload carries: a restore that left a customer's machine needing staff, and a machine in review.
const (
	MetricPortalRestoreAttention = "portal_restore_attention"
	MetricPortalMachineReview    = "portal_machine_review"
)

// Dispatcher sends a notification to a configured channel.
type Dispatcher interface {
	Send(ctx context.Context, config json.RawMessage, payload AlertPayload) error
	Type() string
}

// Registry maps channel_type strings to Dispatcher implementations.
type Registry struct {
	dispatchers map[string]Dispatcher
}

// NewRegistry creates a new dispatcher registry.
func NewRegistry() *Registry {
	return &Registry{dispatchers: make(map[string]Dispatcher)}
}

// Register adds a dispatcher to the registry.
func (r *Registry) Register(d Dispatcher) {
	r.dispatchers[d.Type()] = d
}

// Get returns the dispatcher for a channel type.
func (r *Registry) Get(channelType string) (Dispatcher, bool) {
	d, ok := r.dispatchers[channelType]
	return d, ok
}

// Types returns the registered channel types in no particular order.
// Used by the DLQ replay handler to validate that a stored channel_type is
// still serviceable before attempting a replay.
func (r *Registry) Types() []string {
	out := make([]string, 0, len(r.dispatchers))
	for t := range r.dispatchers {
		out = append(out, t)
	}
	return out
}

// BuildRegistry constructs a Registry pre-populated with every dispatcher
// shipped by Nexara. Both the API server and the scheduler call this so that
// adding a new dispatcher is a single-site change.
func BuildRegistry() *Registry {
	r := NewRegistry()
	r.Register(&SMTPDispatcher{})
	r.Register(&SlackDispatcher{})
	r.Register(&DiscordDispatcher{})
	r.Register(&TeamsDispatcher{})
	r.Register(&TelegramDispatcher{})
	r.Register(&WebhookDispatcher{})
	r.Register(&PagerDutyDispatcher{})
	return r
}
