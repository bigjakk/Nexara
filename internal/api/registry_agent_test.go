package api

import (
	"cmp"
	"net/http"
	"net/http/httptest"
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
const guestAgentRouteCount = 1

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
