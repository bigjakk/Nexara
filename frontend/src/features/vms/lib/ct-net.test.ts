import { describe, it, expect } from "vitest";
import {
  parseCTNet,
  buildCTNet,
  emptyCTNet,
  nicProblem,
  offersHostManaged,
} from "./ct-net";

describe("CT NIC round-trip", () => {
  // The panel diffs buildCTNet(parseCTNet(raw)) against raw to decide whether
  // there are unsaved changes. Anything but a byte-identical rebuild leaves it
  // permanently dirty and strips the missing keys on save.
  it.each([
    // What Proxmox actually writes for a container NIC.
    "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:01,ip=dhcp,type=veth",
    // Unmodelled keys beyond type.
    "name=eth0,bridge=vmbr0,ip=dhcp,type=veth,link_down=1",
    "name=eth0,bridge=vmbr0,type=veth,trunks=10;20;30",
    // firewall=0 spelled out rather than omitted.
    "name=eth0,bridge=vmbr0,ip=dhcp,firewall=0,type=veth",
    // Every modelled key present.
    "name=eth0,bridge=vmbr0,hwaddr=AA:BB:CC:DD:EE:FF,ip=10.0.0.5/24,gw=10.0.0.1,ip6=auto,gw6=fe80::1,firewall=1,rate=10,mtu=1400,tag=42,type=veth",
    // Unmodelled key first, to prove position is preserved too.
    "type=veth,name=eth0,bridge=vmbr0,ip=dhcp",
  ])("rebuilds %j unchanged", (raw) => {
    expect(buildCTNet(parseCTNet(raw))).toBe(raw);
  });

  it("keeps unmodelled keys when a modelled field is edited", () => {
    const nic = parseCTNet(
      "name=eth0,bridge=vmbr0,ip=dhcp,type=veth,link_down=1",
    );
    const edited = { ...nic, bridge: "vmbr1" };
    expect(buildCTNet(edited)).toBe(
      "name=eth0,bridge=vmbr1,ip=dhcp,type=veth,link_down=1",
    );
  });

  it("drops a modelled field the user cleared, keeping the rest in place", () => {
    const nic = parseCTNet("name=eth0,bridge=vmbr0,ip=dhcp,type=veth");
    expect(buildCTNet({ ...nic, ip: "" })).toBe(
      "name=eth0,bridge=vmbr0,type=veth",
    );
  });

  it("appends a modelled field that was not in the original string", () => {
    const nic = parseCTNet("name=eth0,bridge=vmbr0,type=veth");
    expect(buildCTNet({ ...nic, tag: "42" })).toBe(
      "name=eth0,bridge=vmbr0,type=veth,tag=42",
    );
  });

  it("toggles firewall without disturbing the other keys", () => {
    const nic = parseCTNet("name=eth0,bridge=vmbr0,firewall=0,type=veth");
    expect(nic.firewall).toBe(false);
    expect(buildCTNet({ ...nic, firewall: true })).toBe(
      "name=eth0,bridge=vmbr0,firewall=1,type=veth",
    );
  });

  // firewall is a boolean, which Proxmox reads as 1, on, yes or true
  // (parse_boolean); one set up as firewall=on is on, and keeps its spelling.
  it.each([
    ["on", true, "0"],
    ["yes", true, "0"],
    ["off", false, "1"],
  ])("reads firewall=%s as %s, keeps it, and toggles it to %s", (v, on, to) => {
    const raw = `name=eth0,bridge=vmbr0,firewall=${v},type=veth`;
    const nic = parseCTNet(raw);
    expect(nic.firewall).toBe(on);
    expect(buildCTNet(nic)).toBe(raw);
    expect(buildCTNet({ ...nic, firewall: !on })).toBe(
      `name=eth0,bridge=vmbr0,firewall=${to},type=veth`,
    );
  });

  it("exposes unmodelled keys separately from the modelled ones", () => {
    const nic = parseCTNet("name=eth0,bridge=vmbr0,ip=dhcp,type=veth");
    expect(nic.bridge).toBe("vmbr0");
    expect([...nic.extra]).toEqual([["type", "veth"]]);
  });

  it("builds a new NIC in canonical order", () => {
    // No original string to preserve, so the modelled order applies.
    const nic = emptyCTNet({
      name: "eth1",
      bridge: "vmbr0",
      ip: "dhcp",
      firewall: true,
    });
    expect(buildCTNet(nic)).toBe("name=eth1,bridge=vmbr0,ip=dhcp,firewall=1");
  });

  it("round-trips an empty string", () => {
    expect(buildCTNet(parseCTNet(""))).toBe("");
  });

  // Proxmox's editor (lxc/Network.js) writes Disconnect and Host-managed as
  // =1 and drops either unticked; a stored spelling stays while its value does.
  it.each([
    [
      "name=eth0,bridge=vmbr0,type=veth",
      { linkDown: true },
      "name=eth0,bridge=vmbr0,type=veth,link_down=1",
    ],
    [
      "name=eth0,bridge=vmbr0,type=veth,link_down=on",
      { hostManaged: true },
      "name=eth0,bridge=vmbr0,type=veth,link_down=on,host-managed=1",
    ],
    [
      "name=eth0,bridge=vmbr0,link_down=1,host-managed=1,type=veth",
      { linkDown: false, hostManaged: false },
      "name=eth0,bridge=vmbr0,type=veth",
    ],
  ])("rebuilds %j with %j as %j", (raw, change, want) => {
    expect(buildCTNet({ ...parseCTNet(raw), ...change })).toBe(want);
  });
});

// pve_verify_mac_addr, and Host-managed with SLAAC on a connected link, which
// queue_pct_config_changes refuses.
it.each([
  ["hwaddr=02:00:00:00:00:01,ip6=auto", null],
  ["hwaddr=03:00:00:00:00:01", "mac"],
  ["host-managed=1,ip6=auto", "slaac"],
  ["host-managed=1,ip6=auto,link_down=1", null],
])("nicProblem(%j) is %s", (raw, want) => {
  expect(nicProblem(parseCTNet(`name=eth0,bridge=vmbr0,${raw}`))).toBe(want);
});

// From pve-manager 9.0.16, an unknown version, or a NIC that has it already.
it.each([
  ["pve-manager/9.0.15/0123abcd", "", false],
  ["pve-manager/9.0.16/0123abcd", "", true],
  ["", "", true],
  ["pve-manager/9.0.15/0123abcd", ",host-managed=0", true],
])("offers Host-managed on %j with %j: %s", (version, extra, want) => {
  const nic = parseCTNet(`name=eth0,bridge=vmbr0${extra}`);
  expect(offersHostManaged(version, nic)).toBe(want);
});
