package handlers

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

// GET …/subscription answers nine of the twelve fields pve-manager
// PVE/API2/Subscription.pm GET returns to a Sys.Audit holder: never the key,
// the server ID or the signature.
func TestNodeSubscriptionReadAnswersNineOfTwelveFields(t *testing.T) {
	t.Parallel()
	const answer = `{"status":"active","checktime":1767225600,"key":"pve2c-0000000000","level":"c",
		"message":"subscription is active","nextduedate":"2027-01-01",
		"productname":"Proxmox VE Community Subscription 2 CPUs/year","regdate":"2026-01-01 00:00:00",
		"serverid":"00000000000000000000000000000000","signature":"AAAA","sockets":2,
		"url":"https://www.proxmox.com/en/proxmox-virtual-environment/pricing"}`
	var sub proxmox.NodeSubscription
	if err := json.Unmarshal([]byte(answer), &sub); err != nil {
		t.Fatalf("decode: %v", err)
	}
	body, err := json.Marshal(nodeSubscriptionForRead(sub))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode the response: %v", err)
	}
	want := []string{"checktime", "level", "message", "nextduedate", "productname", "regdate", "sockets", "status", "url"}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("answered %v, want %v", keys, want)
	}
	if got["sockets"] != float64(2) || got["checktime"] != float64(1767225600) {
		t.Errorf("sockets %v, checktime %v; want 2, 1767225600", got["sockets"], got["checktime"])
	}
}
