import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { fill, setupUser } from "@/test/user";
import { CreateSDNVNetDialog } from "./CreateSDNVNetDialog";
import { clusterAt } from "@/test/cluster-at";
import type { SDNVNet } from "../types/network";

const SDN = "/api/v1/clusters/c1/sdn";
const VNET_PATH = `${SDN}/vnets/vnet01`;
const ZONES = listOf([
  { zone: "zone01", type: "vlan" },
  { zone: "zone02", type: "simple" },
  { zone: "zone03", type: "evpn" },
]);

afterEach(() => {
  vi.unstubAllGlobals();
});

function open(vnet: SDNVNet | undefined) {
  stubApi({
    [`${SDN}/zones`]: ZONES,
    ...(vnet ? { [VNET_PATH]: vnet } : {}),
  });
  const user = setupUser();
  renderWithProviders(
    <CreateSDNVNetDialog
      clusterId="c1"
      {...(vnet ? { initialData: vnet } : {})}
    />,
    { client: clusterAt("9.0") },
  );
  return user;
}

describe("CreateSDNVNetDialog — edit", () => {
  // A held SDN lock is a 423 whose sentence names the way out; it is not a
  // stale digest, so Reload is not offered and Save stays usable.
  it("shows the lock sentence, not the stale notice, when the lock is held", async () => {
    const sentence = "Proxmox's SDN lock is held; release it with force=true.";
    stubApi(
      {
        [`${SDN}/zones`]: ZONES,
        [VNET_PATH]: { vnet: "vnet01", zone: "zone01" },
      },
      {
        [`PUT ${VNET_PATH}`]: () =>
          new Response(JSON.stringify({ error: "locked", message: sentence }), {
            status: 423,
            headers: { "Content-Type": "application/json" },
          }),
      },
    );
    const user = setupUser();
    renderWithProviders(
      <CreateSDNVNetDialog
        clusterId="c1"
        initialData={{ vnet: "vnet01", zone: "zone01" }}
      />,
      { client: clusterAt("9.0") },
    );
    await user.click(screen.getByRole("button", { name: "Edit VNet vnet01" }));
    await user.click(await screen.findByRole("button", { name: "Save" }));
    expect(await screen.findByText(sentence)).toBeInTheDocument();
    expect(screen.queryByText(/Reload/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
  });

  // Left out, an unticked box changed nothing on Proxmox while the save
  // reported success; delete names the option to clear.
  it("deletes a box unticked on an existing VNet", async () => {
    const user = open({
      vnet: "vnet01",
      zone: "zone01",
      tag: 100,
      vlanaware: 1,
      isolate: 1,
    });
    await user.click(screen.getByRole("button", { name: "Edit VNet vnet01" }));
    await user.click(
      await screen.findByRole("checkbox", { name: "Isolate Ports" }),
    );
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(bodiesOf("PUT", VNET_PATH)).toEqual([
        { delete: ["isolate-ports"] },
      ]);
    });
  });

  // Older pve-network has no isolate-ports, and a delete naming it fails the
  // whole edit; a flag never set must send no key at all.
  it("sends nothing for what was not changed", async () => {
    const user = open({
      vnet: "vnet01",
      zone: "zone01",
      tag: 100,
      alias: "lab",
    });
    await user.click(screen.getByRole("button", { name: "Edit VNet vnet01" }));
    await user.click(await screen.findByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(bodiesOf("PUT", VNET_PATH)).toEqual([{}]);
    });
  });
});

// The zone's type gates the tag and VLAN aware, as VnetEdit.js setZoneType
// does; an edit deletes what a field it disables held, with the read's digest.
it.each<{
  name: string;
  vnet?: SDNVNet;
  steps: (user: UserEvent) => Promise<void>;
  check: () => Promise<void>;
}>([
  {
    name: "a simple zone has no tag",
    steps: async () => {
      await screen.findByRole("option", { name: "zone02" });
      fill(screen.getByLabelText("Zone"), "zone02");
    },
    check: async () => {
      expect(screen.getByLabelText("Tag")).toBeDisabled();
      await Promise.resolve();
    },
  },
  {
    name: "an edit in a simple zone deletes the tag it held",
    vnet: { vnet: "vnet01", zone: "zone02", tag: 100, digest: "0f1e2d3c" },
    steps: async (user) => {
      // zone01 comes from the list alone: the zones' types are in.
      await screen.findByRole("option", { name: "zone01" });
      await user.click(screen.getByRole("button", { name: "Save" }));
    },
    check: async () => {
      await waitFor(() => {
        expect(bodiesOf("PUT", VNET_PATH)).toEqual([
          { delete: ["tag"], digest: "0f1e2d3c" },
        ]);
      });
    },
  },
  {
    name: "a VLAN zone needs a tag",
    steps: async (user) => {
      await user.type(screen.getByLabelText("Name"), "vnet01");
      await screen.findByRole("option", { name: "zone01" });
      fill(screen.getByLabelText("Zone"), "zone01");
    },
    check: async () => {
      expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
      await Promise.resolve();
    },
  },
  {
    name: "an EVPN zone has no VLAN aware",
    steps: async () => {
      await screen.findByRole("option", { name: "zone03" });
      fill(screen.getByLabelText("Zone"), "zone03");
    },
    check: async () => {
      expect(
        screen.getByRole("checkbox", { name: "VLAN Aware" }),
      ).toBeDisabled();
      await Promise.resolve();
    },
  },
  {
    name: "an alias Proxmox refuses says why",
    steps: async (user) => {
      await user.type(screen.getByLabelText("Alias"), "lab#1");
    },
    check: async () => {
      expect(
        await screen.findByText(/Only letters, digits, spaces and/),
      ).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
    },
  },
])("$name", async ({ vnet, steps, check }) => {
  const user = open(vnet);
  await user.click(
    screen.getByRole("button", {
      name: vnet ? `Edit VNet ${vnet.vnet}` : "Create VNet",
    }),
  );
  await steps(user);
  await check();
});
