package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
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

// GuestAgentActionCommands are the guest agent commands that change the guest
// and take no parameter (the same table).
var GuestAgentActionCommands = map[string]bool{
	"fsfreeze-freeze": true, "fsfreeze-thaw": true, "fstrim": true,
	"shutdown": true, "suspend-disk": true, "suspend-hybrid": true, "suspend-ram": true,
}

// IsAgentNoAnswer reports whether an agent action got no answer, which is not
// a refusal: it may still be running. A freeze or fstrim outlasts the 30 s
// pveproxy waits for a node's reply (it then relays 596, AnyEvent::HTTP's
// timeout), a suspend that worked is never answered (QMPClient.pm: "got
// timeout"), and the transport may give up first (ErrNoAnswerInTime).
func IsAgentNoAnswer(err error) bool {
	if errors.Is(err, ErrNoAnswerInTime) {
		return true
	}
	var apiErr *APIError
	return errors.As(err, &apiErr) &&
		(apiErr.StatusCode == 596 || strings.Contains(apiErr.Message, "got timeout"))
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

// GuestAgentAction runs one parameterless agent command that changes the
// guest (freeze, thaw, trim, shutdown, suspend) and returns its result. A
// command outside GuestAgentActionCommands is refused unsent. Unlike a read,
// an agent that is not running is the caller's error: nothing was done.
func (c *Client) GuestAgentAction(ctx context.Context, node string, vmid int, command string) (json.RawMessage, error) {
	if !GuestAgentActionCommands[command] {
		return nil, fmt.Errorf("%w: %q is not a guest agent action", ErrInvalidInput, command)
	}
	path, err := guestAgentPath(node, vmid, command)
	if err != nil {
		return nil, err
	}
	var out guestAgentResult
	if err := c.doPost(ctx, path, url.Values{}, &out); err != nil {
		return nil, fmt.Errorf("guest agent %s on VM %d on %s: %w", command, vmid, node, err)
	}
	// A refused command did nothing: not a success to audit or toast.
	if err := agentRefusal(command, out.Result); err != nil {
		return nil, fmt.Errorf("guest agent %s on VM %d on %s: %w", command, vmid, node, err)
	}
	if out.Result == nil {
		return json.RawMessage("null"), nil
	}
	return out.Result, nil
}

// GuestAgentSetUserPassword sets a guest user's password through the agent.
// The password is sent in the request body only; the client's error scrub
// removes it from any text Proxmox echoes (pvefield.Secret names it).
func (c *Client) GuestAgentSetUserPassword(ctx context.Context, node string, vmid int, username, password string, crypted bool) error {
	path, err := guestAgentPath(node, vmid, "set-user-password")
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)
	if crypted {
		form.Set("crypted", "1")
	}
	var out guestAgentResult
	if err := c.doPost(ctx, path, form, &out); err != nil {
		return fmt.Errorf("guest agent set-user-password on VM %d on %s: %w", vmid, node, err)
	}
	if err := agentRefusal("set-user-password", out.Result); err != nil {
		// The guest's words, scrubbed of what was sent as any error text is.
		refused := err.(*AgentRefusedError)
		refused.Desc = cleanErrorText(refused.Desc, c.requestSecrets(form))
		return fmt.Errorf("guest agent set-user-password on VM %d on %s: %w", vmid, node, refused)
	}
	return nil
}
