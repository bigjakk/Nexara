package handlers

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// monitorAnswer is what a monitor command printed.
type monitorAnswer struct {
	Output string `json:"output"`
}

// monitorAuditArgsLimit bounds how much of a command line the audit row keeps.
const monitorAuditArgsLimit = 200

// monitorSecretCommands carry a secret or typed text in their arguments, so
// the audit row names them without it.
var monitorSecretCommands = map[string]bool{
	"set_password": true, "expire_password": true, "ringbuf_write": true, "sendkey": true,
}

// cutRunes is s cut to at most n characters.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

// RunMonitorCommand handles POST /api/v1/clusters/:cluster_id/vms/:vm_id/monitor.
//
// The route declares Permissions{Deferred} and installs no middleware, so this
// is the gate. console:vm always; a command Proxmox lists as Sys.Modify can
// stop or reset the guest and destroy its disks (qemu-io, delvm, block_resize,
// commit), so it also needs manage:cluster, manage:vm, execute:vm and
// delete:vm. help, ? and info need console:vm alone. A root-only or unlisted
// command is refused 400 for every caller and audited as refused: on Proxmox VE
// before 9.0.3 this is the only barrier, as qemu-server has no classes there.
// The audit row names the command and class and keeps the first 200 characters
// of the line, except for the commands in monitorSecretCommands.
func (h *VMHandler) RunMonitorCommand(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	if err := requireClusterPerm(c, "console", "vm", clusterID); err != nil {
		return err
	}
	command := p.String("command")
	name, class, err := proxmox.ClassifyHMPCommand(command)
	if err != nil {
		return monitorRefusal(err)
	}
	if class == proxmox.HMPModify {
		for _, need := range [][2]string{{"manage", "cluster"}, {"manage", "vm"}, {"execute", "vm"}, {"delete", "vm"}} {
			if err := requireClusterPerm(c, need[0], need[1], clusterID); err != nil {
				return err
			}
		}
	}
	vm, node, cluster, px, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if vm.Type != "qemu" {
		return fiber.NewError(fiber.StatusBadRequest, "Only a QEMU VM has a monitor")
	}
	audit := func(classLabel, outcome string, withLine bool) {
		// An unlisted name is whatever was typed (a password, a pasted line): never stored.
		shown := name
		if class == proxmox.HMPUnknown {
			shown = "(unlisted)"
		}
		fields := map[string]string{"command": cutRunes(shown, 64), "class": classLabel, "outcome": outcome}
		if withLine && !monitorSecretCommands[name] {
			fields["line"] = cutRunes(strings.TrimSpace(command), monitorAuditArgsLimit)
		}
		details, _ := json.Marshal(fields)
		AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "monitor_command", details)
	}
	if class != proxmox.HMPNone && class != proxmox.HMPModify {
		audit("refused", "refused", false)
		return monitorRefusal(proxmox.RefuseHMPClass(name, class))
	}
	out, runErr := px.RunMonitorCommand(c.Context(), node.Name, int(vm.Vmid), command)
	outcome := "ok"
	if runErr != nil {
		outcome = "error"
	}
	classLabel := "info"
	if class == proxmox.HMPModify {
		classLabel = "modify"
	}
	// The monitor's own sendkey is the sendkey route's keystroke: one row a minute.
	if name != "sendkey" || h.keyAuditAdmitted(c.Context(), c, vm.ID) {
		audit(classLabel, outcome, true)
	}
	if runErr != nil {
		return mapProxmoxError(runErr)
	}
	return c.JSON(monitorAnswer{Output: out})
}

// monitorRefusal answers a command Nexara will not send: 400, in Proxmox's words.
func monitorRefusal(err error) error {
	return fiber.NewError(fiber.StatusBadRequest, err.Error())
}

// minuteGate admits the first call per key in each clock minute, in this process.
type minuteGate struct {
	mu   sync.Mutex
	seen map[string]int64
}

func (g *minuteGate) first(key string, now time.Time) bool {
	minute := now.Unix() / 60
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.seen[key] == minute {
		return false
	}
	if g.seen == nil {
		g.seen = map[string]int64{}
	}
	if len(g.seen) >= 1024 {
		for k, m := range g.seen {
			if m != minute {
				delete(g.seen, k)
			}
		}
	}
	g.seen[key] = minute
	return true
}

// setNXer is the part of Redis the key gate uses.
type setNXer interface {
	SetNX(ctx context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd
}

// SetSendKeyGate shares the sendkey audit's one-row-a-minute gate across
// replicas through Redis. A Redis that errors leaves each replica its own gate.
func (h *VMHandler) SetSendKeyGate(store setNXer) { h.keyGate = store }

// keyAuditAdmitted reports whether this is the first key of the minute from this
// user to this guest, for both ways a key is sent (the sendkey route and the
// monitor's sendkey command): only that one is audited, since a row per key would
// tell a reader of the audit log how long what was typed is.
func (h *VMHandler) keyAuditAdmitted(ctx context.Context, c fiber.Ctx, vmID uuid.UUID) bool {
	uid, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return false
	}
	now := time.Now()
	key := uid.String() + "/" + vmID.String()
	if h.keyGate != nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		won, err := h.keyGate.SetNX(ctx, "sendkey:"+key+":"+strconv.FormatInt(now.Unix()/60, 10), 1, 2*time.Minute).Result()
		if err == nil {
			return won
		}
	}
	return h.sendKeys.first(key, now)
}

// SendVMKey handles PUT /api/v1/clusters/:cluster_id/vms/:vm_id/sendkey. The
// audit row names no key (keys can be a password typed into the guest) and
// there is one a minute per user and guest (see minuteGate).
func (h *VMHandler) SendVMKey(c fiber.Ctx, p *apischema.Params) error {
	clusterID, vmID, err := guestIDs(p)
	if err != nil {
		return err
	}
	key := p.String("key")
	vm, node, cluster, px, err := h.resolveVM(c, clusterID, vmID)
	if err != nil {
		return err
	}
	if vm.Type != "qemu" {
		return fiber.NewError(fiber.StatusBadRequest, "Only a QEMU VM has a keyboard to send keys to")
	}
	if err := px.SendKey(c.Context(), node.Name, int(vm.Vmid), key); err != nil {
		return mapProxmoxError(err)
	}
	if h.keyAuditAdmitted(c.Context(), c, vm.ID) {
		AuditLog(c, h.queries, h.eventPub, ClusterUUID(cluster.ID), "vm", vm.ID.String(), "sendkey", json.RawMessage(`{}`))
	}
	return c.JSON(fiber.Map{"status": "ok"})
}
