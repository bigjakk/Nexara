import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { clusterAt } from "@/test/cluster-at";
import { makeNode } from "@/test/cluster.fixtures";
import { fill, setupUser } from "@/test/user";
import { CreateSDNControllerDialog } from "./CreateSDNControllerDialog";

afterEach(() => {
  vi.unstubAllGlobals();
});

const SDN = "/api/v1/clusters/c1/sdn";

// Proxmox's controller editors (www/manager6/sdn/controllers/*Edit.js): each
// type's own fields, its required ones, and a BGP or IS-IS controller named
// after its node until the ID is typed over.
it.each<{
  type: string;
  shown: string[];
  hidden: string[];
  /** The POST once the node (bgp, isis) or the ID (evpn) is set. */
  body: Record<string, unknown>;
}>([
  {
    type: "bgp",
    shown: ["Node", "ASN", "Peers", "Loopback Interface"],
    hidden: ["Domain", "Peer Group Name"],
    body: {
      controller: "bgppve-01",
      type: "bgp",
      node: "pve-01",
      asn: 65000,
      peers: "192.0.2.11",
    },
  },
  {
    type: "evpn",
    shown: ["ASN", "Peers", "Peer Group Name", "BGP Mode"],
    hidden: ["Node", "Loopback Interface"],
    body: {
      controller: "ctl01",
      type: "evpn",
      asn: 65000,
      peers: "192.0.2.11",
    },
  },
  {
    type: "isis",
    shown: ["Node", "Domain", "Network entity title", "Interfaces"],
    hidden: ["ASN", "Peers"],
    body: {
      controller: "isispve-01",
      type: "isis",
      node: "pve-01",
      "isis-domain": "example.com",
      "isis-net": "49.0001.0000.0000.0001.00",
      "isis-ifaces": "eno1",
    },
  },
])("a $type controller", async ({ type, shown, hidden, body }) => {
  stubApi({
    "/api/v1/clusters/c1/nodes": listOf([makeNode({ name: "pve-01" })]),
  });
  const user = setupUser();
  renderWithProviders(<CreateSDNControllerDialog clusterId="c1" />, {
    client: clusterAt("9.3"),
  });
  await user.click(screen.getByRole("button", { name: "Create controller" }));
  fill(screen.getByLabelText("Type"), type);
  for (const label of shown) {
    expect(screen.getByLabelText(label)).toBeInTheDocument();
  }
  for (const label of hidden) {
    expect(screen.queryByLabelText(label)).toBeNull();
  }
  const create = screen.getByRole("button", { name: "Create" });
  if (type === "evpn") {
    await user.type(screen.getByLabelText("ID"), "ctl01");
  } else {
    // Without its node the controller cannot be created.
    expect(create).toBeDisabled();
    await screen.findByRole("option", { name: "pve-01" });
    fill(screen.getByLabelText("Node"), "pve-01");
    expect(screen.getByLabelText("ID")).toHaveValue(`${type}pve-01`);
  }
  if (type === "isis") {
    await user.type(screen.getByLabelText("Domain"), "example.com");
    await user.type(
      screen.getByLabelText("Network entity title"),
      "49.0001.0000.0000.0001.00",
    );
    await user.type(screen.getByLabelText("Interfaces"), "eno1");
  } else {
    await user.type(screen.getByLabelText("Peers"), "192.0.2.11");
  }
  await user.click(create);
  await waitFor(() => {
    expect(bodiesOf("POST", `${SDN}/controllers`)).toEqual([body]);
  });
});
