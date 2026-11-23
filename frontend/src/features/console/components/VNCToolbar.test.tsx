import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type RFB from "@novnc/novnc";
import { renderWithProviders } from "@/test/test-utils";
import { GUEST_ACTION_PERMISSIONS, grantPermissions } from "@/test/permissions";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { makeVM } from "@/test/cluster.fixtures";
import type { ConsoleTab } from "../types/console";
import { VNCToolbar } from "./VNCToolbar";

const TAB: ConsoleTab = {
  id: "tab-1",
  clusterID: "c1",
  node: "pve-01",
  vmid: 101,
  type: "vm_vnc",
  label: "VNC: linux01",
  status: "connected",
  reconnectKey: 0,
};

// The console as the toolbar uses it for a paste: keys typed, and focus,
// which noVNC gives its canvas.
function fakeConsole() {
  const canvas = document.createElement("canvas");
  canvas.tabIndex = -1;
  document.body.append(canvas);
  const focus = vi.fn(() => {
    canvas.focus();
  });
  const rfb = { focus, sendKey: vi.fn() } as unknown as RFB;
  return { rfb, focus, canvas };
}

afterEach(() => {
  vi.unstubAllGlobals();
  for (const canvas of document.querySelectorAll("canvas")) canvas.remove();
});

async function openPaste() {
  stubApi({});
  const vnc = fakeConsole();
  const user = userEvent.setup();
  renderWithProviders(<VNCToolbar rfb={vnc.rfb} tab={TAB} />);
  const paste = screen.getByRole("button", { name: "Paste text into console" });
  await user.click(paste);
  const dialog = await screen.findByRole("dialog");
  return { user, paste, dialog, ...vnc };
}

describe("VNCToolbar — paste", () => {
  // To go on typing into the guest. The dialog's focus trap undoes a focus()
  // made while it is still open, so it is made as the dialog closes.
  it("gives focus to the console once the text is sent", async () => {
    const { user, dialog, canvas } = await openPaste();
    await user.type(within(dialog).getByRole("textbox"), "ls");

    await user.click(within(dialog).getByRole("button", { name: "Send" }));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    expect(document.activeElement).toBe(canvas);
  });

  it("gives focus back to the Paste button when cancelled", async () => {
    const { user, paste, dialog, focus } = await openPaste();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    await waitFor(() => {
      expect(document.activeElement).toBe(paste);
    });
    expect(focus).not.toHaveBeenCalled();
  });
});

describe("VNCToolbar — power", () => {
  beforeEach(() => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
  });

  it("offers no power action to a user without execute", async () => {
    grantPermissions("view:vm");
    const api = stubApi({
      "/api/v1/clusters/c1/vms/v1": makeVM({ status: "running" }),
    });
    renderWithProviders(
      <VNCToolbar
        rfb={fakeConsole().rfb}
        tab={{ ...TAB, resourceId: "v1", kind: "vm" }}
      />,
    );
    await waitFor(() => {
      expect(api.sent).toContain("GET /api/v1/clusters/c1/vms/v1");
    });
    expect(screen.queryByRole("button", { name: "Power" })).toBeNull();
    expect(screen.queryByRole("button", { name: /Media/ })).toBeNull();
  });

  it("offers a VM asleep in S3 the actions its QEMU state allows", async () => {
    stubApi({
      "/api/v1/clusters/c1/vms/v1": makeVM({
        status: "running",
        run_state: "suspended",
      }),
    });
    const user = userEvent.setup();
    renderWithProviders(
      <VNCToolbar
        rfb={fakeConsole().rfb}
        tab={{ ...TAB, resourceId: "v1", kind: "vm" }}
      />,
    );
    const power = await screen.findByRole("button", { name: "Power" });
    // Media too: an open menu hides the rest of the toolbar from the queries.
    expect(screen.getByRole("button", { name: "Media" })).toBeInTheDocument();
    await user.click(power);
    const items = screen.getAllByRole("menuitem").map((i) => i.textContent);
    expect(items).toEqual(["Stop", "Reset", "Resume"]);
  });
});

describe("VNCToolbar — media", () => {
  // Cloud-init also reads media=cdrom; Eject must name the real CD drive.
  it("ejects the CD drive, not the cloud-init drive, naming it when there are two", async () => {
    grantPermissions(...GUEST_ACTION_PERMISSIONS);
    stubApi({
      "/api/v1/clusters/c1/vms/v1": makeVM({ status: "running" }),
      "/api/v1/clusters/c1/vms/v1/config": {
        ide2: "store01:vm-101-cloudinit,media=cdrom",
        ide3: "local:iso/linux01.iso,media=cdrom",
        sata0: "none,media=cdrom",
      },
    });
    const user = userEvent.setup();
    renderWithProviders(
      <VNCToolbar
        rfb={fakeConsole().rfb}
        tab={{ ...TAB, resourceId: "v1", kind: "vm" }}
      />,
    );
    await user.click(await screen.findByRole("button", { name: "Media" }));
    expect(screen.queryByRole("menuitem", { name: /ide2/ })).toBeNull();
    await user.click(
      await screen.findByRole("menuitem", { name: "Eject ide3" }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", "/api/v1/clusters/c1/vms/v1/media")).toEqual([
        { volid: "none", device: "ide3" },
      ]);
    });
  });
});
