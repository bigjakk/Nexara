package proxmox

import (
	"encoding/json"
	"testing"
)

// The JSON here is what PVE emits (the API schema, and Diskmanage.pm's get_smart_data for the
// SMART rows the schema leaves untyped). Each test failed against the structs that shipped
// before it, which answered 500 on every call with, verbatim (grep a log line to land here):
// 	json: cannot unmarshal string into Go struct field DiskSMARTData.attributes.0.id of type int
// 	json: cannot unmarshal number into Go struct field .0.port of type string

// TestSMARTAttributeDecodesPVEShape pins the mixed number/string shape of a
// single ATA attribute row.
//
// The padding on "id" is the load-bearing part. Diskmanage.pm matches the
// ID# column as ([ \d]{2}\d) and assigns the capture verbatim, so a
// single-digit id arrives as "  1", not "1". A FlexInt that fed that to
// strconv.Atoi without trimming would decode it as 0 — no error, no 500,
// just every attribute below 100 reported as id 0 — so this test is what
// separates a working fix from a silent one.
func TestSMARTAttributeDecodesPVEShape(t *testing.T) {
	t.Parallel()

	const payload = `{
		"health": "PASSED",
		"type": "ata",
		"attributes": [
			{"id": "  1", "name": "Raw_Read_Error_Rate", "flags": "POSR-K",
			 "value": 100, "worst": 100, "threshold": 0, "raw": "0"},
			{"id": " 12", "name": "Power_Cycle_Count", "flags": "-O--CK",
			 "value": 99, "worst": 99, "threshold": 0, "raw": "412"},
			{"id": "194", "name": "Temperature_Celsius", "flags": "-O---K",
			 "value": 64, "worst": 45, "threshold": 0, "raw": "36"}
		]
	}`

	var got DiskSMARTData
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("decoding PVE's SMART payload: %v", err)
	}

	if got.Health != "PASSED" || got.Type != "ata" {
		t.Fatalf("health/type = %q/%q, want PASSED/ata", got.Health, got.Type)
	}

	want := []SMARTAttribute{
		{ID: 1, Name: "Raw_Read_Error_Rate", Flags: "POSR-K", Value: 100, Worst: 100, Threshold: 0, Raw: "0"},
		{ID: 12, Name: "Power_Cycle_Count", Flags: "-O--CK", Value: 99, Worst: 99, Threshold: 0, Raw: "412"},
		{ID: 194, Name: "Temperature_Celsius", Flags: "-O---K", Value: 64, Worst: 45, Threshold: 0, Raw: "36"},
	}
	if len(got.Attributes) != len(want) {
		t.Fatalf("decoded %d attributes, want %d", len(got.Attributes), len(want))
	}
	for i, w := range want {
		if got.Attributes[i] != w {
			t.Errorf("attribute %d = %+v, want %+v", i, got.Attributes[i], w)
		}
	}
}

// TestSMARTAttributeIDMarshalsAsNumber pins the outward half of the contract.
// The SPA types id as `number` (SMARTAttributeResponse in
// frontend/src/features/clusters/api/cluster-queries.ts) and keys the table
// row on it, so a FlexInt that grew a MarshalJSON emitting a string would
// break the consumer even though the decode had been fixed.
func TestSMARTAttributeIDMarshalsAsNumber(t *testing.T) {
	t.Parallel()

	b, err := json.Marshal(SMARTAttribute{ID: 194, Name: "Temperature_Celsius"})
	if err != nil {
		t.Fatalf("marshalling attribute: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("re-reading marshalled attribute: %v", err)
	}
	if string(raw["id"]) != "194" {
		t.Errorf("id marshalled as %s, want the bare number 194", raw["id"])
	}
}

// TestNodeUSBDeviceDecodesPVEShape covers the opposite mismatch: PVE declares
// port as "type": "integer", and the struct read it as a string.
func TestNodeUSBDeviceDecodesPVEShape(t *testing.T) {
	t.Parallel()

	const payload = `[
		{"busnum": 1, "devnum": 2, "port": 3, "prodid": "0024", "vendid": "1d6b",
		 "product": "xHCI Host Controller", "manufacturer": "Linux Foundation",
		 "speed": "480", "class": 9, "usbpath": "1", "level": 1}
	]`

	var got []NodeUSBDevice
	if err := json.Unmarshal([]byte(payload), &got); err != nil {
		t.Fatalf("decoding PVE's USB payload: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("decoded %d devices, want 1", len(got))
	}
	if got[0].Port != "3" {
		t.Errorf("port = %q, want %q", got[0].Port, "3")
	}
	if got[0].Busnum != 1 || got[0].Devnum != 2 || got[0].Class != 9 {
		t.Errorf("busnum/devnum/class = %d/%d/%d, want 1/2/9",
			got[0].Busnum, got[0].Devnum, got[0].Class)
	}
}

// TestNodeUSBDevicePortMarshalsAsString is the USB counterpart to the SMART
// marshal test: the SPA's NodeUSBDevice types port as `string`, and this
// endpoint has never successfully returned a body, so the first one it does
// return is the one that sets the contract.
func TestNodeUSBDevicePortMarshalsAsString(t *testing.T) {
	t.Parallel()

	b, err := json.Marshal(NodeUSBDevice{Port: "3"})
	if err != nil {
		t.Fatalf("marshalling device: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("re-reading marshalled device: %v", err)
	}
	if string(raw["port"]) != `"3"` {
		t.Errorf(`port marshalled as %s, want the quoted string "3"`, raw["port"])
	}
}

// TestFlexIntAcceptsPaddedNumericStrings exercises the trim directly, at the
// type rather than through a caller, so the reason the SMART fix works is
// stated somewhere that does not depend on smartctl's column layout.
func TestFlexIntAcceptsPaddedNumericStrings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  FlexInt
	}{
		{"bare number", `5`, 5},
		{"unpadded string", `"5"`, 5},
		{"leading spaces", `"  1"`, 1},
		{"one leading space", `" 12"`, 12},
		{"trailing space", `"7 "`, 7},
		{"negative, padded", `" -3"`, -3},
		{"non-numeric falls back to zero", `"default"`, 0},
		{"empty string falls back to zero", `""`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got FlexInt
			if err := json.Unmarshal([]byte(tt.input), &got); err != nil {
				t.Fatalf("unmarshalling %s: %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("FlexInt(%s) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

// TestVirtualMachineGuestReportsMemory decodes the three ballooninfo shapes a
// running VM's full status takes (PVE's query-balloon extension) and pins
// qemu-server's rule: mem is the guest's own figure only when both total_mem
// and free_mem are present.
func TestVirtualMachineGuestReportsMemory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload string
		want    bool
	}{
		{"driver statistics", `{"vmid": 101, "status": "running", "mem": 6442450944, "maxmem": 8589934592,
			"ballooninfo": {"actual": 8589934592, "max_mem": 8589934592, "total_mem": 8217534464,
			 "free_mem": 1775083520, "mem_swapped_in": 0, "mem_swapped_out": 0,
			 "major_page_faults": 1406, "minor_page_faults": 51022387, "last_update": 1760870400}}`, true},
		{"balloon device, no driver statistics", `{"vmid": 102, "status": "running", "mem": 8657043456,
			"maxmem": 8589934592, "ballooninfo": {"actual": 8589934592, "max_mem": 8589934592}}`, false},
		{"no balloon device", `{"vmid": 103, "status": "running", "mem": 4425015296, "maxmem": 4294967296}`, false},
		{"null is not defined", `{"vmid": 104, "ballooninfo": {"total_mem": null, "free_mem": null}}`, false},
		{"an odd type still decodes", `{"vmid": 105, "ballooninfo": {"total_mem": 8.2e9, "free_mem": "1775083520"}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var vm VirtualMachine
			if err := json.Unmarshal([]byte(tt.payload), &vm); err != nil {
				t.Fatalf("decoding PVE's VM status: %v", err)
			}
			if got := vm.GuestReportsMemory(); got != tt.want {
				t.Errorf("GuestReportsMemory() = %v, want %v", got, tt.want)
			}
		})
	}
}

// The OSD tree answer carries the cluster's OSD flags beside the tree, comma-joined
// and left out when none is set (PVE::API2::Ceph::OSD, "we want this for the noout
// flag"); a flag is a whole name, not a part of one.
func TestCephOSDResponseReportsClusterFlags(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, payload string
		want          bool
	}{
		{"noout among others", `{"root":{"type":"root"},"flags":"noout,sortbitwise,recovery_deletes"}`, true},
		{"noout alone", `{"root":{"type":"root"},"flags":"noout"}`, true},
		{"other flags", `{"root":{"type":"root"},"flags":"sortbitwise,noup,nodown"}`, false},
		{"a longer name that contains it", `{"root":{"type":"root"},"flags":"nooutrecover"}`, false},
		{"none set, the key left out", `{"root":{"type":"root"}}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var resp CephOSDResponse
			if err := json.Unmarshal([]byte(tt.payload), &resp); err != nil {
				t.Fatalf("decoding the OSD answer: %v", err)
			}
			if got := resp.HasFlag("noout"); got != tt.want {
				t.Errorf("HasFlag(noout) = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPVEReadsDecode pins loosely typed PVE fields that used to fail a whole read: a list sent
// for registered-tags, quoted numbers (max_workers, ATA rpm), the number 0 for arm64 cpuinfo.mhz,
// and fractional CPU counts from a container with a cpulimit and no cores.
func TestPVEReadsDecode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload string
		into    any
		check   func(t *testing.T, v any)
	}{
		{"options", `{"registered-tags":["tag01","tag02"],"max_workers":"4","allowed-tags":[]}`, &ClusterOptions{}, func(t *testing.T, v any) {
			o := v.(*ClusterOptions)
			if o.RegisteredTags != "tag01;tag02" || o.MaxWorkers != 4 {
				t.Errorf("got %q / %d", o.RegisteredTags, o.MaxWorkers)
			}
		}},
		// PVE's content index int()s size and vmid but passes ctime through from lvs as a
		// string on LVM and LVM-thin stores; size/vmid as strings are covered defensively.
		{"lvm-thin content strings", `{"volid":"local-lvm:vm-101-disk-0","content":"images","format":"raw","size":"1073741824","ctime":"1700000000","vmid":"101"}`, &StorageContent{}, func(t *testing.T, v any) {
			c := v.(*StorageContent)
			if c.VMID != 101 || c.CTime != 1700000000 || c.Size != 1073741824 {
				t.Errorf("got vmid=%d ctime=%d size=%d", c.VMID, c.CTime, c.Size)
			}
		}},
		{"disk rpm string", `{"rpm":"7200"}`, &NodeDisk{}, func(t *testing.T, v any) {
			if got := v.(*NodeDisk).RPM; got != 7200 {
				t.Errorf("rpm = %d", got)
			}
		}},
		{"arm64 mhz number", `{"cpuinfo":{"mhz":0}}`, &NodeStatus{}, func(t *testing.T, v any) {}},
		{"x86 mhz string", `{"cpuinfo":{"mhz":"2400.000"}}`, &NodeStatus{}, func(t *testing.T, v any) {
			if got := v.(*NodeStatus).CPUInfo.MHz; got != "2400.000" {
				t.Errorf("mhz = %q", got)
			}
		}},
		{"resource maxcpu", `{"maxcpu":0.5}`, &ClusterResource{}, func(t *testing.T, v any) {
			if got := v.(*ClusterResource).MaxCPU; got != 1 {
				t.Errorf("maxcpu = %d, want 1 (rounded up)", got)
			}
		}},
		{"container cpus", `{"cpus":0.5}`, &Container{}, func(t *testing.T, v any) {
			if got := v.(*Container).CPUs; got != 1 {
				t.Errorf("cpus = %d, want 1 (rounded up)", got)
			}
		}},
		{"pool member maxcpu", `{"maxcpu":0.5}`, &PoolMember{}, func(t *testing.T, v any) {
			if got := v.(*PoolMember).MaxCPU; got != 1 {
				t.Errorf("maxcpu = %d, want 1 (rounded up)", got)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := json.Unmarshal([]byte(tt.payload), tt.into); err != nil {
				t.Fatalf("decode: %v", err)
			}
			tt.check(t, tt.into)
		})
	}
}
