package proxmox

import (
	"context"
	"net/http"
	"reflect"
	"testing"
)

// TestNodePCIDeviceReadCarriesSubsystemNamesAndSRIOV reads a PCI list in pve-common's
// shape (SysFSTools.pm lspci, verbose, which hardware/pci returns whole): the subsystem
// names from pci.ids, a physical function's virtfns and its virtual function's physfn
// (pve-common 9.1.12).
func TestNodePCIDeviceReadCarriesSubsystemNamesAndSRIOV(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve-01/hardware/pci": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, []map[string]any{
				{"id": "0000:01:00.0", "class": "0x020000", "vendor": "0x1234", "device": "0x0001", "iommugroup": 14,
					"vendor_name": "Vendor01", "device_name": "Device01", "subsystem_vendor": "0x1234",
					"subsystem_device": "0x0002", "subsystem_vendor_name": "Vendor01 Europe",
					"subsystem_device_name": "Device01 Dual Port",
					"virtfns":               map[string]string{"virtfn0": "0000:01:10.0", "virtfn1": "0000:01:10.4"}},
				{"id": "0000:01:10.0", "class": "0x020000", "vendor": "0x1234", "device": "0x0003", "iommugroup": 30,
					"physfn": "0000:01:00.0"},
			})
		},
	})
	t.Cleanup(srv.Close)

	got, err := newTestClient(t, srv.URL).ListNodePCIDevices(context.Background(), "pve-01")
	if err != nil {
		t.Fatalf("ListNodePCIDevices: %v", err)
	}
	want := []NodePCIDevice{
		{ID: "0000:01:00.0", Class: "0x020000", Vendor: "0x1234", Device: "0x0001", IOMMUGroup: 14,
			VendorName: "Vendor01", DeviceName: "Device01", SubsystemVendor: "0x1234", SubsystemDevice: "0x0002",
			SubsystemVendorName: "Vendor01 Europe", SubsystemDeviceName: "Device01 Dual Port",
			VirtFns: map[string]string{"virtfn0": "0000:01:10.0", "virtfn1": "0000:01:10.4"}},
		{ID: "0000:01:10.0", Class: "0x020000", Vendor: "0x1234", Device: "0x0003", IOMMUGroup: 30,
			PhysFn: "0000:01:00.0"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the PCI read is\n %+v\nwant\n %+v", got, want)
	}
}
