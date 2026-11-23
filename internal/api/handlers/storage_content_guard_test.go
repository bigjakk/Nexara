package handlers

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

func TestContentDeleteRefusal(t *testing.T) {
	t.Parallel()
	nodeA, nodeB := uuid.New(), uuid.New()
	guestOn := func(n uuid.UUID) func(context.Context, int32) (db.Vm, error) {
		return func(_ context.Context, vmid int32) (db.Vm, error) {
			return db.Vm{Vmid: vmid, Name: "linux01", NodeID: n}, nil
		}
	}
	none := func(context.Context, int32) (db.Vm, error) { return db.Vm{}, pgx.ErrNoRows }
	broken := func(context.Context, int32) (db.Vm, error) { return db.Vm{}, errors.New("db down") }
	tests := []struct {
		name   string
		volume string
		shared bool
		find   func(context.Context, int32) (db.Vm, error)
		want   int // 0 = allowed
	}{
		{"shared store, guest exists", "store01:vm-101-disk-0", true, guestOn(nodeB), http.StatusConflict},
		{"dir store, directory owns a free file name", "store01:100/imported.qcow2", true, guestOn(nodeB), http.StatusConflict},
		{"local store, guest on the same node", "store01:vm-101-disk-0", false, guestOn(nodeA), http.StatusConflict},
		{"local store, guest on another node", "store01:vm-101-disk-0", false, guestOn(nodeB), 0},
		{"no guest", "store01:vm-101-disk-0", true, none, 0},
		{"ISO named like a disk", "store01:iso/vm-101-x.iso", true, guestOn(nodeA), 0},
		{"backup", "store01:backup/vzdump-qemu-101-2026_01_01-00_00_00.vma.zst", true, guestOn(nodeA), 0},
		{"lookup error", "store01:vm-101-disk-0", true, broken, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := contentDeleteRefusal(t.Context(), tt.volume, tt.shared, nodeA, tt.find)
			var fe *fiber.Error
			got := 0
			if errors.As(err, &fe) {
				got = fe.Code
			} else if err != nil {
				t.Fatalf("unexpected error %v", err)
			}
			if got != tt.want {
				t.Errorf("status = %d, want %d (err %v)", got, tt.want, err)
			}
		})
	}
}
