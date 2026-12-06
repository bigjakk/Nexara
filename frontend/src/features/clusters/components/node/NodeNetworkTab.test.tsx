import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { createAppQueryClient } from "@/test/app-query-client";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { NetworkTab } from "./NodeNetworkTab";

afterEach(() => {
  vi.unstubAllGlobals();
});

const VMBR0 = { iface: "vmbr0", type: "bridge", active: 1, autostart: 1 };
const NODE_PATH = "/api/v1/clusters/c1/networks/pve-01";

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
      "/api/v1/clusters/c1/networks/pve-01": listOf([VMBR0]),
      "/api/v1/clusters/c1/networks/pve-01/vmbr0": VMBR0,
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
    await within(dialog).findByDisplayValue("vmbr0");
    expect(
      within(dialog).queryByRole("button", { name: "Save" }) !== null,
    ).toBe(edit);
  },
);

// VRF and IPv4 forwarding are a node's from pve-manager 9.2.34: an older node
// is offered neither, in the table or in Create.
it.each([
  { version: "pve-manager/9.2.33/0123abcd", offered: false },
  { version: "pve-manager/9.2.34/0123abcd", offered: true },
])(
  "on $version VRF and IPv4 forwarding are offered: $offered",
  async ({ version, offered }) => {
    grantPermissions("manage:network");
    stubApi({
      [NODE_PATH]: listOf([VMBR0]),
      "/api/v1/clusters/c1/nodes": listOf([
        { name: "pve-01", pve_version: version },
      ]),
    });
    const user = setupUser();
    const client = createAppQueryClient();
    renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />, {
      client,
    });
    await screen.findByText("vmbr0");
    // Until the node list answers, the version is not known and both show.
    await waitFor(() => {
      expect(client.getQueryData(["clusters", "c1", "nodes"])).toBeDefined();
    });
    await waitFor(() => {
      expect(
        screen.queryByRole("columnheader", { name: "IPv4 forwarding" }) !==
          null,
      ).toBe(offered);
    });

    await user.click(screen.getByRole("button", { name: "Create interface" }));
    const dialog = await screen.findByRole("dialog");
    expect({
      vrf: within(dialog).queryByLabelText("VRF") !== null,
      forward:
        within(dialog).queryByRole("combobox", { name: "IPv4 forwarding" }) !==
        null,
    }).toEqual({ vrf: offered, forward: offered });
  },
);

// The dialog's wiring of Proxmox's suggestion (forwardAfterVRFChange): a VRF
// picked turns forwarding on, and Create sends both.
it("a VRF picked in Create turns IPv4 forwarding on, and both are sent", async () => {
  grantPermissions("manage:network");
  stubApi({ [NODE_PATH]: listOf([VMBR0]) });
  const user = setupUser();
  renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />);
  await user.click(
    await screen.findByRole("button", { name: "Create interface" }),
  );
  const dialog = await screen.findByRole("dialog");
  await user.type(within(dialog).getByPlaceholderText("e.g. vmbr1"), "vmbr9");
  await user.type(within(dialog).getByLabelText("VRF"), "vrf01");
  expect(
    within(dialog).getByRole("combobox", { name: "IPv4 forwarding" }),
  ).toHaveTextContent("Enabled");

  await user.click(within(dialog).getByRole("button", { name: "Create" }));
  await waitFor(() => {
    expect(bodiesOf("POST", NODE_PATH)).toEqual([
      expect.objectContaining({
        iface: "vmbr9",
        vrf: "vrf01",
        "ip-forward": 1,
      }),
    ]);
  });
});

// An edit opens from the interface's own read, not the list's row: here only
// the read has a VRF. Emptied, it and forwarding at Default go into delete.
it("an edit opens from the interface's read and clears its VRF and forwarding with delete", async () => {
  grantPermissions("manage:network");
  stubApi({
    [NODE_PATH]: listOf([VMBR0]),
    [`${NODE_PATH}/vmbr0`]: { ...VMBR0, vrf: "vrf01", "ip-forward": 1 },
  });
  const user = setupUser();
  renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />);
  await user.click(await screen.findByRole("button", { name: "Edit vmbr0" }));
  const dialog = await screen.findByRole("dialog");
  const vrf = await within(dialog).findByLabelText("VRF");
  expect(vrf).toHaveValue("vrf01");

  await user.clear(vrf);
  await user.click(
    within(dialog).getByRole("combobox", { name: "IPv4 forwarding" }),
  );
  await user.click(await screen.findByRole("option", { name: "Default" }));
  await user.click(within(dialog).getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(bodiesOf("PUT", `${NODE_PATH}/vmbr0`)).toEqual([
      expect.objectContaining({ delete: ["vrf", "ip-forward"] }),
    ]);
  });
});

// Proxmox's editor: an SDN fabric's interface (vrf-readonly) without a VRF
// cannot be given one.
it("an SDN fabric's interface without a VRF takes none", async () => {
  grantPermissions("manage:network");
  stubApi({
    [NODE_PATH]: listOf([VMBR0]),
    [`${NODE_PATH}/vmbr0`]: { ...VMBR0, "vrf-readonly": 1 },
  });
  const user = setupUser();
  renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />);
  await user.click(await screen.findByRole("button", { name: "Edit vmbr0" }));
  const dialog = await screen.findByRole("dialog");
  expect(await within(dialog).findByLabelText("VRF")).toBeDisabled();
  expect(dialog).toHaveTextContent(
    "This interface belongs to an SDN fabric; its VRF can only be removed.",
  );
});

// A node judged older hides VRF and forwarding, so an unrelated edit must keep
// a VRF its read has (pve-common 9.2.13 under an older pve-manager, or a stale
// node version), not name it in delete.
it("an edit on an older node keeps the VRF it does not show", async () => {
  grantPermissions("manage:network");
  stubApi({
    [NODE_PATH]: listOf([VMBR0]),
    [`${NODE_PATH}/vmbr0`]: { ...VMBR0, vrf: "vrf01", "ip-forward": 1 },
    "/api/v1/clusters/c1/nodes": listOf([
      { name: "pve-01", pve_version: "pve-manager/9.2.33/0123abcd" },
    ]),
  });
  const user = setupUser();
  const client = createAppQueryClient();
  renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />, {
    client,
  });
  await screen.findByText("vmbr0");
  await waitFor(() => {
    expect(client.getQueryData(["clusters", "c1", "nodes"])).toBeDefined();
  });
  await user.click(screen.getByRole("button", { name: "Edit vmbr0" }));
  const dialog = await screen.findByRole("dialog");
  await within(dialog).findByDisplayValue("vmbr0");
  expect(within(dialog).queryByLabelText("VRF")).toBeNull();

  await user.click(within(dialog).getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(bodiesOf("PUT", `${NODE_PATH}/vmbr0`)).toHaveLength(1);
  });
  expect(bodiesOf("PUT", `${NODE_PATH}/vmbr0`)[0]).not.toHaveProperty("delete");
});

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

// Proxmox's Alternative Names column: drawn, with the names, only when some
// interface has them; the edit form shows them read only.
it("shows an interface's alternative names, and no column without any", async () => {
  grantPermissions("manage:network");
  const withNames = {
    ...VMBR0,
    iface: "eno1",
    type: "eth",
    altnames: ["enp1s0", "enx02"],
  };
  stubApi({
    [NODE_PATH]: listOf([VMBR0, withNames]),
    [`${NODE_PATH}/eno1`]: withNames,
  });
  const user = setupUser();
  renderWithProviders(<NetworkTab clusterId="c1" nodeName="pve-01" />);
  await screen.findByText("enp1s0, enx02");
  expect(screen.getByText("Alternative Names")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Edit eno1" }));
  const dialog = await screen.findByRole("dialog");
  expect(
    await within(dialog).findByDisplayValue("enp1s0, enx02"),
  ).toBeDisabled();
});
