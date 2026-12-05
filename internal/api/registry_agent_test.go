package api

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const agentPath = "/api2/json/nodes/pve-01/qemu/101/agent/"

// guestAgentRouteCount is how many endpoints registerGuestAgentEndpoints declares.
const guestAgentRouteCount = 9

// GET …/agent/:command runs each read under the HTTP method Proxmox registers it with
// (ping and fsfreeze-status are POST there) and answers the agent's result; a command
// outside the enum, exec included, is 400 and never sent.
func TestGuestAgentReadRoute(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, command, wantMethod string
		wantStatus                int
		wantBody                  string
		answer                    string // Proxmox's reply; the default is a one-filesystem result
		answerStatus              int
	}{
		{"GET read", "get-fsinfo", "GET", http.StatusOK, `{"running":true,"result":[{"name":"sda1"}]}`, "", 0},
		{"POST read", "fsfreeze-status", "POST", http.StatusOK, `{"running":true,"result":[{"name":"sda1"}]}`, "", 0},
		{"not a read", "exec", "", http.StatusBadRequest, "", "", 0},
		// qemu-ga's refusal arrives as 200 with result.error, never as data.
		{"agent refuses", "get-fsinfo", "GET", http.StatusBadGateway, "",
			`{"data":{"result":{"error":{"class":"CommandNotFound","desc":"the command is disabled"}}}}`, 0},
		{"older node", "get-load", "GET", http.StatusUnprocessableEntity, "",
			`{"data":null,"message":"Method not implemented"}`, http.StatusNotImplemented},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			answer := cmp.Or(tt.answer, `{"data":{"result":[{"name":"sda1"}]}}`)
			if tt.answerStatus != 0 {
				pve.refuse(agentPath+tt.command, tt.answerStatus, answer)
			} else {
				pve.reply(agentPath+tt.command, answer)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			path := clusterScope + "/vms/:vm_id/agent/:command"
			e := declaredEndpoint(t, fiber.MethodGet, path)
			e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).ReadGuestAgent
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			app := newRegistryApp(t, noAuth(), e)

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(),
				":command", tt.command).Replace(path)
			status, body := sendBody(t, app, httptest.NewRequest(http.MethodGet, target, nil))
			reqs := pve.requests()
			sent := ""
			if len(reqs) == 1 {
				sent = reqs[0].method
			}
			if status != tt.wantStatus || sent != tt.wantMethod ||
				(tt.wantBody != "" && strings.TrimSpace(string(body)) != tt.wantBody) {
				t.Errorf("answered %d %s after %q; want %d %s after %q", status, body, sent,
					tt.wantStatus, tt.wantBody, tt.wantMethod)
			}
		})
	}
}

// Every read in the client's table is in the route's enum, so a command added to one
// cannot be missing from the other.
func TestGuestAgentReadEnumIsTheClientsTable(t *testing.T) {
	t.Parallel()
	e := declaredEndpoint(t, fiber.MethodGet, clusterScope+"/vms/:vm_id/agent/:command")
	if got, want := len(e.Parameters["command"].Enum), len(proxmox.GuestAgentReadCommands); got != want {
		t.Errorf("enum has %d commands, the client reads %d", got, want)
	}
}

// Each agent action is its own route under the permission Proxmox's privilege maps to
// (filesystem work manage, power execute); the password change needs manage AND console.
func TestGuestAgentActionPermissions(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"fsfreeze-freeze": "manage:vm", "fsfreeze-thaw": "manage:vm", "fstrim": "manage:vm",
		"shutdown": "execute:vm", "suspend-disk": "execute:vm", "suspend-hybrid": "execute:vm", "suspend-ram": "execute:vm",
	}
	for command := range proxmox.GuestAgentActionCommands {
		e := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/vms/:vm_id/agent/"+command)
		if got := e.Permissions.Check.String(); got != want[command] {
			t.Errorf("%s needs %s, want %s", command, got, want[command])
		}
	}
	if len(want) != len(proxmox.GuestAgentActionCommands) {
		t.Errorf("the table names %d actions, the client runs %d", len(want), len(proxmox.GuestAgentActionCommands))
	}
	e := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/vms/:vm_id/agent/set-user-password")
	if len(e.Permissions.AllOf) != 2 || e.Permissions.AllOf[0].String() != "manage:vm" || e.Permissions.AllOf[1].String() != "console:vm" {
		t.Errorf("set-user-password needs %+v, want manage:vm and console:vm", e.Permissions.AllOf)
	}
}

// An action posts its Proxmox route and is audited by command; one the agent or Proxmox
// refuses did nothing and writes no row. The password reaches Proxmox alone: not the
// audit row, not the error text even when Proxmox or the guest echoes it.
func TestGuestAgentWritesAreAuditedWithoutThePassword(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t-Pa55word"
	creds := `{"username":"alice","password":"` + secret + `"}`
	form := map[string][]string{"username": {"alice"}, "password": {secret}}
	// Proxmox hands qemu-ga base64(password), which the guest's refusal can repeat.
	b64 := base64.StdEncoding.EncodeToString([]byte(secret))
	// qemu-ga's refusal is 200 with result.error, in the guest's own words.
	agentRefusal := `{"data":{"result":{"error":{"class":"GenericError","desc":"cannot set ` + b64 + `"}}}}`
	tests := []struct {
		name, path, body string
		answer           string // Proxmox's reply; default an empty result
		answerStatus     int
		wantStatus       int
		form             url.Values
		audit            auditRowWant // none: no row
	}{
		{"freeze", "fsfreeze-freeze", "", "", 0, 200, nil,
			auditRow("vm", "", "agent_fsfreeze_freeze", `{"command":"fsfreeze-freeze"}`)},
		{"password", "set-user-password", creds, "", 0, 200, form,
			auditRow("vm", "", "agent_set_user_password", `{"crypted":false,"username":"alice"}`)},
		{"freeze refused by the agent", "fsfreeze-freeze", "",
			`{"data":{"result":{"error":{"class":"CommandNotFound","desc":"disabled"}}}}`, 0, 502, nil, auditRowWant{}},
		// No answer: pveproxy's 596 or QMP's "got timeout". The action may be running, so it
		// is audited as an attempt and answered 504.
		{"freeze past pveproxy's 30 s", "fsfreeze-freeze", "", `{"data":null,"message":"timeout"}`, 596, 504, nil,
			auditRow("vm", "", "agent_fsfreeze_freeze", `{"command":"fsfreeze-freeze","outcome":"no answer"}`)},
		{"freeze timed out in QMP", "fsfreeze-freeze", "", `{"data":null,"message":"VM 101 qmp command failed - got timeout"}`,
			http.StatusInternalServerError, 504, nil,
			auditRow("vm", "", "agent_fsfreeze_freeze", `{"command":"fsfreeze-freeze","outcome":"no answer"}`)},
		{"password refused by the agent", "set-user-password", creds, agentRefusal, 0, 502, form, auditRowWant{}},
		{"password refused by Proxmox", "set-user-password", creds,
			`{"data":null,"message":"cannot set password ` + secret + `"}`, http.StatusInternalServerError, 502, form, auditRowWant{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			answer := cmp.Or(tt.answer, `{"data":{"result":null}}`)
			if tt.answerStatus != 0 {
				pve.refuse(agentPath+tt.path, tt.answerStatus, answer)
			} else {
				pve.reply(agentPath+tt.path, answer)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			path := clusterScope + "/vms/:vm_id/agent/" + tt.path
			e := declaredEndpoint(t, fiber.MethodPost, path)
			h := handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil)
			e.Handler = h.AgentFreeze
			if tt.path == "set-user-password" {
				e.Handler = h.SetGuestUserPassword
			}
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			app := newRegistryApp(t, noAuth(), e)
			tt.audit.resourceID = guestID.String()

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(path)
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(tt.body))
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			status, raw := sendBody(t, app, req)
			if strings.Contains(string(raw), secret) || strings.Contains(string(raw), b64) {
				t.Errorf("the response carries the password: %s", raw)
			}
			rows := store.auditRows()
			for _, row := range rows {
				if strings.Contains(fmt.Sprint(row...), secret) {
					t.Errorf("an audit row carries the password: %v", row)
				}
			}
			if status != tt.wantStatus {
				t.Fatalf("status = %d (%s), want %d", status, raw, tt.wantStatus)
			}
			if sent := pve.requests(); len(sent) != 1 || sent[0].path != agentPath+tt.path || !sameForm(sent[0].form, tt.form) {
				t.Errorf("Proxmox received %+v, want one post of %v", sent, tt.form)
			}
			if tt.audit == (auditRowWant{resourceID: guestID.String()}) {
				if len(rows) != 0 {
					t.Errorf("a refused action wrote %d audit row(s): %v", len(rows), rows)
				}
				return
			}
			if row := oneAccessAuditRow(t, rows); row != tt.audit {
				t.Errorf("audit row = %+v, want %+v", row, tt.audit)
			}
		})
	}
}
