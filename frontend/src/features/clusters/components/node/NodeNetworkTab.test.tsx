import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { createAppQueryClient } from "@/test/app-query-client";
import { renderWithProviders } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { NetworkTab } from "./NodeNetworkTab";

afterEach(() => {
  vi.unstubAllGlobals();
});

// An interface's edit takes manage:network and its delete delete:network; a
// Viewer was offered both on every row, and the server refused them. Without
// manage:network the row's View opens the form read-only instead.
it.each([
  { permissions: [], edit: false, remove: false },
  { permissions: ["manage:network"], edit: true, remove: false },
  { permissions: ["delete:network"], edit: false, remove: true },
])(
  "with $permissions offers a row's edit: $edit, delete: $remove",
  async ({ permissions, edit, remove }) => {
    grantPermissions(...permissions);
    stubApi({
      "/api/v1/clusters/c1/networks/pve-01": listOf([
        { iface: "vmbr0", type: "bridge", active: 1, autostart: 1 },
      ]),
    });
    const user = setupUser();
    renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />);
    await screen.findByText("vmbr0");

    const offered = (name: string) =>
      screen.queryByRole("button", { name }) !== null;
    expect({
      edit: offered("Edit vmbr0"),
      view: offered("View vmbr0"),
      remove: offered("Delete vmbr0"),
    }).toEqual({ edit, view: !edit, remove });

    await user.click(
      screen.getByRole("button", { name: `${edit ? "Edit" : "View"} vmbr0` }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).queryByRole("button", { name: "Save" }) !== null,
    ).toBe(edit);
  },
);

// As Proxmox's Network view: Apply and Revert only while the node holds
// pending changes, with their diff shown; Nexara offered both blind. A read
// that fails leaves both on, and the confirmation says it could not look.
it.each([
  {
    name: "a diff",
    read: { pending: true, diff: "+auto vmbr99" },
    confirm: "+auto vmbr99",
  },
  { name: "no changes", read: { pending: false, diff: "" }, confirm: null },
  {
    name: "a failed read",
    read: null,
    confirm: "Could not read the pending changes.",
  },
])(
  "with $name the Apply confirmation says $confirm",
  async ({ read, confirm }) => {
    grantPermissions("manage:network");
    stubApi({
      "/api/v1/clusters/c1/networks/pve-01": listOf([
        { iface: "vmbr0", type: "bridge", active: 1, autostart: 1 },
      ]),
      "/api/v1/clusters/c1/networks/pve-01/pending":
        read ??
        (() => Response.json({ message: "no answer" }, { status: 502 })),
    });
    const user = setupUser();
    renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />);
    await screen.findByText("vmbr0");
    if (read?.pending) {
      await screen.findByRole("heading", { name: "Pending changes" });
    }

    const apply = screen.getByRole("button", { name: "Apply config" });
    const revert = screen.getByRole("button", { name: "Revert" });
    if (confirm === null) {
      await waitFor(() => {
        expect(apply).toBeDisabled();
      });
      expect(revert).toBeDisabled();
    } else {
      await waitFor(() => {
        expect(revert).toBeEnabled();
      });
      await user.click(apply);
      const dialog = await screen.findByRole("alertdialog");
      expect(await within(dialog).findByText(confirm)).toBeInTheDocument();
    }
    expect(
      screen.queryByRole("heading", {
        name: "Pending changes",
        hidden: true,
      }) !== null,
    ).toBe(read?.pending === true);
  },
);

// Apply and Revert are off on the pending read's answer, so the answer is not
// taken from a cache, where a change staged in Proxmox since would not show;
// and until the read answers both stay off.
it.each([
  { name: "an answer cached as nothing pending", cached: true, enabled: true },
  { name: "a read still in flight", cached: false, enabled: false },
])(
  "with $name, Apply and Revert enabled: $enabled",
  async ({ cached, enabled }) => {
    grantPermissions("manage:network");
    stubApi({
      "/api/v1/clusters/c1/networks/pve-01": listOf([
        { iface: "vmbr0", type: "bridge", active: 1, autostart: 1 },
      ]),
      "/api/v1/clusters/c1/networks/pve-01/pending": cached
        ? { pending: true, diff: "+auto vmbr99" }
        : () => new Promise<Response>(() => undefined),
    });
    const client = createAppQueryClient();
    if (cached) {
      client.setQueryData(
        ["networks", "interfaces", "c1", "pve-01", "pending"],
        {
          pending: false,
          diff: "",
        },
      );
    }
    renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />, {
      client,
    });
    await screen.findByText("vmbr0");
    if (cached) await screen.findByRole("heading", { name: "Pending changes" });
    for (const name of ["Apply config", "Revert"]) {
      expect(
        screen.getByRole("button", { name }).hasAttribute("disabled"),
      ).toBe(!enabled);
    }
  },
);
