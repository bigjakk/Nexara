import { describe, expect, it } from "vitest";
import { stopOverruleState } from "./useStopOverrule";

// Proxmox's Stop window: the box from pve-manager 8.2.0 (or a node not read
// yet), ticked while a shutdown runs, off for a guest in HA, which qemu-server
// refuses; an ignored HA resource is not managed.
describe("stopOverruleState", () => {
  it.each([
    [
      "a node on 8.2.0, shutdown running",
      "pve-manager/8.2.0/abc",
      "",
      true,
      { offered: true, disabled: false, ticked: true },
    ],
    [
      "a node on 8.1.10",
      "pve-manager/8.1.10/abc",
      "",
      true,
      { offered: false, disabled: false, ticked: true },
    ],
    [
      "a node not read yet, no shutdown",
      "",
      "",
      false,
      { offered: true, disabled: false, ticked: false },
    ],
    [
      "an HA-managed guest",
      "pve-manager/9.3.1/abc",
      "started",
      true,
      { offered: true, disabled: true, ticked: false },
    ],
    [
      "an ignored HA resource",
      "pve-manager/9.3.1/abc",
      "ignored",
      true,
      { offered: true, disabled: false, ticked: true },
    ],
  ])("%s", (_name, version, haState, shutdownRunning, want) => {
    expect(stopOverruleState(version, haState, shutdownRunning)).toEqual(want);
  });
});
