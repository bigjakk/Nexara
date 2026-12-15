package ws

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/bigjakk/nexara/internal/events"
)

// Client → Server message types.
const (
	MsgTypeSubscribe   = "subscribe"
	MsgTypeUnsubscribe = "unsubscribe"
	MsgTypePing        = "ping"
)

// Server → Client message types.
const (
	MsgTypeWelcome    = "welcome"
	MsgTypeSubscribed = "subscribed"
	MsgTypeData       = "data"
	MsgTypeError      = "error"
	MsgTypePong       = "pong"
)

// channelPattern validates client-facing channel names like
// "cluster:<uuid>:metrics", "system:events" or "system:audit".
//
// system:events and system:audit are deliberately separate rooms. Audit
// entries name who did what to which user, setting, role or API key, so the
// audit stream is gated on view:audit at subscribe time (see
// Client.canSubscribe). Operational system events — task updates, report
// completion, PBS changes — carry no such subject and need only some permission,
// at any scope, which keeps the task feed working for roles that cannot read
// the audit log while an account holding none gets nothing.
var channelPattern = regexp.MustCompile(
	`^(cluster:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}:(metrics|alerts|events|audit)|system:(events|audit))$`,
)

const (
	// SystemEventsChannel carries non-cluster operational events.
	SystemEventsChannel = "system:events"
	// SystemAuditChannel carries non-cluster audit entries.
	SystemAuditChannel = "system:audit"
	// AuditChannelKind is the trailing segment of a cluster audit room
	// (cluster:<uuid>:audit).
	AuditChannelKind = "audit"
)

// ChannelKind returns the trailing segment of a cluster channel
// ("metrics", "alerts", "events", "audit"). Returns "" for system channels.
func ChannelKind(ch string) string {
	if !strings.HasPrefix(ch, "cluster:") {
		return ""
	}
	parts := strings.SplitN(ch, ":", 3)
	if len(parts) != 3 {
		return ""
	}
	return parts[2]
}

// IncomingMessage is a message sent from a WebSocket client.
type IncomingMessage struct {
	Type     string   `json:"type"`
	Channels []string `json:"channels,omitempty"`
}

// OutgoingMessage is a message sent from the server to a WebSocket client.
type OutgoingMessage struct {
	Type    string          `json:"type"`
	Channel string          `json:"channel,omitempty"`
	Message string          `json:"message,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// ValidateChannel checks whether a client-facing channel name is valid.
func ValidateChannel(ch string) bool {
	return channelPattern.MatchString(ch)
}

// ChannelClusterID extracts the cluster UUID from a channel name like
// `cluster:<uuid>:metrics`. Returns ("", false) for the `system:events`
// channel and for any malformed input. Used by the WS subscribe path
// to enforce RBAC on cluster-scoped subscriptions (security review H1):
// the channel format alone is no authorization — every cluster channel
// must be cross-checked against the user's view:cluster permission for
// that specific cluster_id before adding the client to the room.
func ChannelClusterID(ch string) (string, bool) {
	if !strings.HasPrefix(ch, "cluster:") {
		return "", false
	}
	parts := strings.SplitN(ch, ":", 3)
	if len(parts) != 3 {
		return "", false
	}
	return parts[1], true
}

// ClientChannelToRedis converts a client-facing channel name to the corresponding Redis pub/sub channel.
// Example: "cluster:<uuid>:metrics" → "nexara:metrics:<uuid>"
// Example: "system:events"          → "nexara:events:system"
func ClientChannelToRedis(ch string) (string, error) {
	if !ValidateChannel(ch) {
		return "", fmt.Errorf("invalid channel format: %s", ch)
	}
	if ch == SystemEventsChannel {
		return events.SystemRedisChannel, nil
	}
	if ch == SystemAuditChannel {
		return events.SystemAuditRedisChannel, nil
	}
	parts := strings.SplitN(ch, ":", 3)
	// parts = ["cluster", "<uuid>", "metrics|alerts|events"]
	return fmt.Sprintf("nexara:%s:%s", parts[2], parts[1]), nil
}

// RedisChannelToClient converts a Redis pub/sub channel name to the client-facing channel name.
// Example: "nexara:metrics:<uuid>" → "cluster:<uuid>:metrics"
// Example: "nexara:events:system"  → "system:events"
func RedisChannelToClient(ch string) (string, error) {
	// Strip "nexara:" prefix.
	if !strings.HasPrefix(ch, "nexara:") {
		return "", fmt.Errorf("unknown Redis channel: %s", ch)
	}
	rest := strings.TrimPrefix(ch, "nexara:")
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("malformed Redis channel: %s", ch)
	}
	kind := parts[0]       // "metrics", "alerts", or "events"
	identifier := parts[1] // cluster UUID or "system"

	switch kind {
	case "metrics", "alerts":
		return fmt.Sprintf("cluster:%s:%s", identifier, kind), nil
	case "audit":
		return fmt.Sprintf("cluster:%s:audit", identifier), nil
	case "events":
		switch identifier {
		case "system":
			return SystemEventsChannel, nil
		case "system-audit":
			return SystemAuditChannel, nil
		}
		return fmt.Sprintf("cluster:%s:events", identifier), nil
	default:
		return "", fmt.Errorf("unknown channel kind: %s", kind)
	}
}

// newWelcomeMsg creates a welcome message.
func newWelcomeMsg() []byte {
	b, _ := json.Marshal(OutgoingMessage{Type: MsgTypeWelcome, Message: "connected"})
	return b
}

// newSubscribedMsg creates a subscribed confirmation message.
func newSubscribedMsg(channel string) []byte {
	b, _ := json.Marshal(OutgoingMessage{Type: MsgTypeSubscribed, Channel: channel})
	return b
}

// newDataMsg creates a data message with a payload.
func newDataMsg(channel string, payload json.RawMessage) []byte {
	b, _ := json.Marshal(OutgoingMessage{Type: MsgTypeData, Channel: channel, Payload: payload})
	return b
}

// newErrorMsg creates an error message.
func newErrorMsg(msg string) []byte {
	b, _ := json.Marshal(OutgoingMessage{Type: MsgTypeError, Message: msg})
	return b
}

// newPongMsg creates a pong message.
// newForbiddenChannelMsg tells a client that its subscription to channel was
// dropped because it may no longer hold it (Client.recheckSubscriptions).
func newForbiddenChannelMsg(channel string) []byte {
	b, _ := json.Marshal(OutgoingMessage{Type: MsgTypeError, Channel: channel, Message: "forbidden"})
	return b
}

func newPongMsg() []byte {
	b, _ := json.Marshal(OutgoingMessage{Type: MsgTypePong})
	return b
}
