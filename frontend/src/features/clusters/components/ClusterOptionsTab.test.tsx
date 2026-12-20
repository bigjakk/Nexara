import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, within } from "@testing-library/react";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { ClusterOptionsTab } from "./ClusterOptionsTab";

const CLUSTER = "cccccccc-0000-0000-0000-000000000009";
const OPTIONS = `/api/v1/clusters/${CLUSTER}/options`;

// Proxmox returns next-id and crs parsed; a save that edits neither must not
// send them, or the keys the form does not own (unique, enforce, auto
// rebalance) are dropped.
describe("ClusterOptionsTab save", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it.each([
    [
      "an untouched next-id",
      { "next-id": { lower: 100, upper: 1000000, unique: 1 } },
      ["Email from", "ops@example.com"],
      { email_from: "ops@example.com" },
    ],
    [
      "an untouched crs",
      { crs: { ha: "static", "ha-auto-rebalance": 1 } },
      ["Email from", "ops@example.com"],
      { email_from: "ops@example.com" },
    ],
    [
      "an edited next-id keeps its unique",
      { "next-id": { lower: 100, upper: 1000000, unique: 1 } },
      ["Next VMID lower bound", "200"],
      { "next-id": "lower=200,upper=1000000,unique=1" },
    ],
    // type is required and only shown: a new value starts at secure.
    [
      "a new replication network",
      {},
      ["Replication network", "192.0.2.0/24"],
      { replication: "type=secure,network=192.0.2.0/24" },
    ],
    // A stored option without a network would replace the migration fallback.
    [
      "an emptied replication network",
      { replication: { network: "192.0.2.0/24", type: "secure" } },
      ["Replication network", ""],
      { delete: "replication" },
    ],
    [
      "an untouched replication",
      { replication: { network: "192.0.2.0/24", type: "insecure" } },
      ["Email from", "ops@example.com"],
      { email_from: "ops@example.com" },
    ],
    // allow-subdomains has no field and is kept. Nexara's read: keys sorted, flags as text.
    [
      "an edited WebAuthn origin",
      {
        webauthn: {
          "allow-subdomains": "0",
          id: "pve.example.com",
          origin: "https://pve.example.com",
          rp: "pve.example.com",
        },
      },
      ["WebAuthn origin", "https://pve.example.com:8006"],
      {
        webauthn:
          "allow-subdomains=0,id=pve.example.com,origin=https://pve.example.com:8006,rp=pve.example.com",
      },
    ],
    [
      "a new API token policy",
      {},
      ["Maximum lifetime", "30"],
      { "token-policy": "require-expiry=1,max-lifetime=2592000" },
    ],
    [
      "a new consent text",
      {},
      ["Consent text", "hz consent"],
      { "consent-text": "aHogY29uc2VudA==" },
    ],
  ])(
    "a save sends only what it edits: %s",
    async (_name, opts, [label, value], body) => {
      grantPermissions("manage:cluster");
      stubApi({
        [OPTIONS]: opts,
        [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
        [`/api/v1/clusters/${CLUSTER}/tags`]: {},
        [`/api/v1/clusters/${CLUSTER}/networks`]: [],
      });
      const user = setupUser();
      renderWithProviders(
        <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.2" />,
      );
      await user.click(await screen.findByRole("button", { name: "General" }));
      fill(await screen.findByLabelText(label as string), value as string);
      // The save bar is shown above and below the form.
      const [save] = screen.getAllByRole("button", { name: "Save changes" });
      if (!save) throw new Error("no Save changes button");
      await user.click(save);
      await screen.findAllByText("Datacenter options saved.");
      expect(bodiesOf("PUT", OPTIONS)).toEqual([body]);
    },
  );

  // Proxmox takes any WebAuthn ID and fails only at sign-in, so a change that
  // breaks the entries made under the stored one is sent only once confirmed.
  it("a changed WebAuthn ID is saved only once confirmed", async () => {
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: {
        webauthn: {
          id: "pve.example.com",
          origin: "https://pve.example.com:8006",
          rp: "pve.example.com",
        },
      },
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [`/api/v1/clusters/${CLUSTER}/tags`]: {},
      [`/api/v1/clusters/${CLUSTER}/networks`]: [],
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    await user.click(await screen.findByRole("button", { name: "General" }));
    fill(await screen.findByLabelText("WebAuthn ID"), "example.com");
    const [save] = screen.getAllByRole("button", { name: "Save changes" });
    if (!save) throw new Error("no Save changes button");
    await user.click(save);
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog).toHaveTextContent(
      "WebAuthn second factors already registered stop working",
    );
    expect(bodiesOf("PUT", OPTIONS)).toEqual([]);
    await user.click(
      within(dialog).getByRole("button", { name: "Save anyway" }),
    );
    await screen.findAllByText("Datacenter options saved.");
    expect(bodiesOf("PUT", OPTIONS)).toEqual([
      {
        webauthn:
          "id=example.com,origin=https://pve.example.com:8006,rp=pve.example.com",
      },
    ]);
  });

  // Proxmox's 25 keyboard layouts and 27 languages, not a subset of them.
  it("offers Proxmox's keyboard layouts and languages", async () => {
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: {},
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [`/api/v1/clusters/${CLUSTER}/tags`]: {},
      [`/api/v1/clusters/${CLUSTER}/networks`]: [],
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    await user.click(await screen.findByRole("button", { name: "General" }));
    await user.click(await screen.findByLabelText("Keyboard layout"));
    await user.click(
      await screen.findByRole("option", { name: "French (Belgium)" }),
    );
    await user.click(screen.getByLabelText("Language"));
    await user.click(
      await screen.findByRole("option", { name: "ქართული - Georgian" }),
    );
    const [save] = screen.getAllByRole("button", { name: "Save changes" });
    if (!save) throw new Error("no Save changes button");
    await user.click(save);
    await screen.findAllByText("Datacenter options saved.");
    expect(bodiesOf("PUT", OPTIONS)).toEqual([
      { keyboard: "fr-be", language: "ka" },
    ]);
  });
});

describe("ClusterOptionsTab clearing", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("an emptied Max workers is deleted, never sent as 0", async () => {
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: { max_workers: 8 },
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [`/api/v1/clusters/${CLUSTER}/tags`]: {},
      [`/api/v1/clusters/${CLUSTER}/networks`]: [],
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.2" />,
    );
    await user.click(await screen.findByRole("button", { name: "General" }));
    fill(await screen.findByLabelText("Max workers"), "");
    const [save] = screen.getAllByRole("button", { name: "Save changes" });
    if (!save) throw new Error("no Save changes button");
    await user.click(save);
    await screen.findAllByText("Datacenter options saved.");
    expect(bodiesOf("PUT", OPTIONS)).toEqual([{ delete: "max_workers" }]);
  });

  it("emptied registered tags and a default user access are cleared in one save", async () => {
    const TAGS = `/api/v1/clusters/${CLUSTER}/tags`;
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: {},
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [TAGS]: {
        registered_tags: "tag01;tag02",
        user_tag_access: {
          "user-allow": "none",
        },
      },
      [`/api/v1/clusters/${CLUSTER}/networks`]: [],
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.2" />,
    );
    await user.click(await screen.findByRole("button", { name: "Tags" }));
    fill(await screen.findByLabelText("Registered tags"), "");
    await user.click(screen.getByLabelText("User tag access"));
    await user.click(
      await screen.findByRole("option", { name: "Default (free)" }),
    );
    await user.click(screen.getByRole("button", { name: "Save tags" }));
    await vi.waitFor(() => {
      expect(bodiesOf("PUT", TAGS)).toEqual([
        { delete: "registered-tags,user-tag-access" },
      ]);
    });
  });

  it("a tag shape is saved with the tags as tag_style", async () => {
    const TAGS = `/api/v1/clusters/${CLUSTER}/tags`;
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: {},
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [TAGS]: { registered_tags: "", user_tag_access: {}, tag_style: {} },
      [`/api/v1/clusters/${CLUSTER}/networks`]: [],
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    await user.click(await screen.findByRole("button", { name: "Tags" }));
    await user.click(await screen.findByLabelText("Tag shape"));
    await user.click(await screen.findByRole("option", { name: "Dense" }));
    await user.click(screen.getByRole("button", { name: "Save tags" }));
    await vi.waitFor(() => {
      expect(bodiesOf("PUT", TAGS)).toEqual([{ tag_style: "shape=dense" }]);
    });
  });

  // Saving tags with nothing changed says so, as the general options do.
  it("Save tags with nothing changed says so", async () => {
    const TAGS = `/api/v1/clusters/${CLUSTER}/tags`;
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: {},
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [TAGS]: { registered_tags: "", user_tag_access: {}, tag_style: {} },
      [`/api/v1/clusters/${CLUSTER}/networks`]: [],
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    await user.click(await screen.findByRole("button", { name: "Tags" }));
    await user.click(await screen.findByRole("button", { name: "Save tags" }));
    expect(screen.getByText("No changes to save.")).toBeInTheDocument();
    expect(bodiesOf("PUT", TAGS)).toEqual([]);
  });
});

// Proxmox's Cluster Nodes grid shows a Link column per link in use; the join
// panel names the node a new one joins through, with its fingerprint.
describe("ClusterOptionsTab cluster info", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("Cluster info shows the links in use and the preferred node's fingerprint", async () => {
    grantPermissions("manage:cluster");
    stubApi({
      [OPTIONS]: {},
      [`/api/v1/clusters/${CLUSTER}/description`]: { description: "" },
      [`/api/v1/clusters/${CLUSTER}/tags`]: {},
      [`/api/v1/clusters/${CLUSTER}/config/join`]: {
        preferred_node: "pve-02",
        totem: { cluster_name: "cluster01" },
        nodelist: [
          { name: "pve-01", ring0_addr: "192.0.2.11", pve_fp: "AA:BB:CC:01" },
          { name: "pve-02", ring0_addr: "192.0.2.12", pve_fp: "AA:BB:CC:02" },
        ],
      },
      [`/api/v1/clusters/${CLUSTER}/config/nodes`]: {
        items: [
          { name: "pve-01", nodeid: 1, ring0_addr: "192.0.2.11" },
          { name: "pve-02", nodeid: 2, ring2_addr: "192.0.2.32" },
        ],
        total: 2,
      },
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    await user.click(
      await screen.findByRole("button", { name: "Cluster info" }),
    );
    expect(
      await screen.findByRole("columnheader", { name: "Link 2" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Link 1" })).toBeNull();
    expect(await screen.findByText("AA:BB:CC:02")).toBeInTheDocument();
  });
});

// The datacenter's notes are read under manage:cluster: a viewer's tab must
// not ask for them, and says who can read them.
describe("ClusterOptionsTab notes", () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("a viewer is told who can read the notes and never requests them", async () => {
    grantPermissions("view:cluster");
    const { sent } = stubApi({
      [OPTIONS]: {},
      [`/api/v1/clusters/${CLUSTER}/tags`]: {},
    });
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    expect(
      await screen.findByText(
        "Notes are visible to users who can manage this cluster.",
      ),
    ).toBeInTheDocument();
    await vi.waitFor(() => {
      expect(sent).toContain(`GET ${OPTIONS}`);
    });
    expect(sent).not.toContain(`GET /api/v1/clusters/${CLUSTER}/description`);
  });

  it("shows the notes as Markdown, and Edit opens the stored text in the dialog and saves it", async () => {
    // The Markdown body is a lazy chunk: load it before rendering, so findBy's
    // one second is not spent waiting for it under a loaded full run.
    await import("@/components/MarkdownNotesBody");
    grantPermissions("manage:cluster");
    const DESC = `/api/v1/clusters/${CLUSTER}/description`;
    const { sent } = stubApi({
      [OPTIONS]: {},
      [DESC]: { description: "**stored** notes" },
      [`/api/v1/clusters/${CLUSTER}/tags`]: {},
    });
    const user = setupUser();
    renderWithProviders(
      <ClusterOptionsTab clusterId={CLUSTER} pveVersion="9.3" />,
    );
    expect(
      await screen.findByText("stored", { selector: "strong" }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Edit notes" }));
    const box = await screen.findByRole("textbox", {
      name: "Edit datacenter notes",
    });
    expect(box).toHaveValue("**stored** notes");
    fill(box, "new notes");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(sent).toContain(`PUT ${DESC}`);
    });
    expect(bodiesOf("PUT", DESC)).toEqual([{ description: "new notes" }]);
  });
});
