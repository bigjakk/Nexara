package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

// GuestAgentReadCommands are the guest agent commands that only read: the
// HTTP method Proxmox registers each under (qemu-server
// PVE/API2/Qemu/Agent.pm, $guest_agent_commands). ping and fsfreeze-status
// are POST there although they change nothing. exec, file-read and
// file-write are not here; the guest tools own them.
var GuestAgentReadCommands = map[string]string{
	"ping": "POST", "fsfreeze-status": "POST",
	"get-load": "GET", "get-cpustats": "GET", "get-diskstats": "GET", "get-time": "GET", "info": "GET",
	"network-get-interfaces": "GET", "get-vcpus": "GET", "get-fsinfo": "GET", "get-disks": "GET",
	"get-memory-blocks": "GET", "get-memory-block-info": "GET", "get-host-name": "GET",
	"get-osinfo": "GET", "get-users": "GET", "get-timezone": "GET",
}

func guestAgentPath(node string, vmid int, command string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVMID(vmid); err != nil {
		return "", err
	}
	return "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid) + "/agent/" + command, nil
}

// AgentRefusedError is a command the guest's agent turned down. Proxmox
// answers it with HTTP 200 and {"result":{"error":{"class":…,"desc":…}}}
// (qemu-ga refuses what its blocklist or its state, a frozen filesystem say,
// does not allow), so it is not an APIError and must not read as an answer.
type AgentRefusedError struct {
	Command string
	Class   string
	Desc    string // the guest's own words, cleaned
}

func (e *AgentRefusedError) Error() string {
	return fmt.Sprintf("the guest agent refused %s: %s", e.Command, e.Desc)
}

// agentRefusal is the refusal a result carries, or nil. Only a top-level
// {"error":{…}} object counts: no agent command answers with such a key.
func agentRefusal(command string, result json.RawMessage) error {
	var probe struct {
		Error *struct {
			Class string `json:"class"`
			Desc  string `json:"desc"`
		} `json:"error"`
	}
	if len(result) == 0 || result[0] != '{' || json.Unmarshal(result, &probe) != nil || probe.Error == nil {
		return nil
	}
	return &AgentRefusedError{
		Command: command,
		Class:   cleanErrorText(probe.Error.Class, newErrorSecrets()),
		Desc:    cleanErrorText(probe.Error.Desc, newErrorSecrets()),
	}
}

// IsAgentRefused reports whether err is a command the guest's agent refused.
func IsAgentRefused(err error) bool {
	var refused *AgentRefusedError
	return errors.As(err, &refused)
}

// guestAgentResult is what every agent command answers: {"result": …}, in
// QEMU guest agent's own shape. A missing result stays null.
type guestAgentResult struct {
	Result json.RawMessage `json:"result"`
}

// GuestAgentRead runs one read-only agent command and returns its result as
// the agent sent it, or (nil, nil) when no agent answers. A command outside
// GuestAgentReadCommands is refused unsent.
func (c *Client) GuestAgentRead(ctx context.Context, node string, vmid int, command string) (json.RawMessage, error) {
	method, ok := GuestAgentReadCommands[command]
	if !ok {
		return nil, fmt.Errorf("%w: %q is not a guest agent read command", ErrInvalidInput, command)
	}
	path, err := guestAgentPath(node, vmid, command)
	if err != nil {
		return nil, err
	}
	var out guestAgentResult
	if method == "POST" {
		err = c.doPost(ctx, path, url.Values{}, &out)
	} else {
		err = c.do(ctx, path, &out)
	}
	if err != nil {
		if isAgentNotRunning(err) || IsGuestNotRunningError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("guest agent %s on VM %d on %s: %w", command, vmid, node, err)
	}
	if err := agentRefusal(command, out.Result); err != nil {
		return nil, fmt.Errorf("guest agent %s on VM %d on %s: %w", command, vmid, node, err)
	}
	if out.Result == nil {
		return json.RawMessage("null"), nil
	}
	return out.Result, nil
}
