import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen } from "@testing-library/react";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { PBSNetworkPanel } from "./PBSNetworkPanel";
import { PBSNetworkTimeTab } from "./PBSNetworkTimeTab";
import { PBSNotesTab } from "./PBSNotesTab";
import { PBSOtherTab } from "./PBSOtherTab";
import { preloadMarkdownNotes } from "@/test/lazy-chunks";

const ID = "p1";
const OPTIONS = `/api/v1/pbs-servers/${ID}/node/options`;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function reads(extra: Record<string, unknown>) {
  return {
    "/api/v1/pbs-servers": listOf([]),
    [`/api/v1/pbs-servers/${ID}/node-status`]: {
      version: "4.2",
      release: "14",
      repoid: "0123abcd",
      status: null,
    },
    ...extra,
  };
}

describe("PBS node options", () => {
  it("Notes show as Markdown and Save sends the text with the read's save token", async () => {
    await preloadMarkdownNotes();
    grantPermissions("manage:pbs");
    stubApi(
      reads({
        [`/api/v1/pbs-servers/${ID}/node/notes`]: {
          description: "**stored** notes",
          save_token: "v1.tok",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSNotesTab pbsId={ID} />);
    expect(
      await screen.findByText("stored", { selector: "strong" }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Edit notes" }));
    const box = await screen.findByRole("textbox", {
      name: "Edit the server's notes",
    });
    expect(box).toHaveValue("**stored** notes");
    fill(box, "new notes");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", OPTIONS)).toEqual([
        { description: "new notes", save_token: "v1.tok" },
      ]);
    });
  });

  it("Other sends only what changed: an emptied option as a clear, the consent text as base64", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    stubApi(
      reads({
        [OPTIONS]: {
          config: {
            "email-from": "pbs@example.com",
            "http-proxy": "http://192.0.2.9:3128",
          },
          save_token: "v1.tok",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSOtherTab pbsId={ID} />);
    const email = await screen.findByLabelText("Email from address");
    fill(email, "");
    fill(screen.getByLabelText("Consent text"), "Authorised use ünly");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", OPTIONS)).toEqual([
        {
          "consent-text": btoa("Authorised use \xc3\xbcnly"),
          delete: ["email-from"],
          save_token: "v1.tok",
        },
      ]);
    });
  });
});

describe("PBS Network/Time", () => {
  it("DNS Save sends the changed keys, an emptied resolver as a clear, with the read's digest", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    const dns = `/api/v1/pbs-servers/${ID}/node/dns`;
    stubApi(
      reads({
        [`/api/v1/pbs-servers/${ID}/node/time`]: {
          timezone: "Etc/UTC",
          time: 1,
          localtime: 1,
        },
        [dns]: {
          config: {
            search: "example.com",
            dns1: "192.0.2.53",
            dns2: "192.0.2.54",
          },
          digest: "d1",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSNetworkTimeTab pbsId={ID} />);
    await user.click(
      await screen.findByRole("button", { name: "Edit DNS settings" }),
    );
    fill(await screen.findByLabelText("DNS server 2"), "");
    fill(screen.getByLabelText("DNS server 1"), "192.0.2.60");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", dns)).toEqual([
        { digest: "d1", dns1: "192.0.2.60", delete: ["dns2"] },
      ]);
    });
  });
});

describe("PBS network interfaces", () => {
  it("Apply asks first, warns of a lost connection, then starts the task", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    const network = `/api/v1/pbs-servers/${ID}/node/network`;
    const { sent } = stubApi(
      reads({
        [network]: {
          interfaces: [
            {
              name: "vmbr0",
              type: "bridge",
              active: true,
              autostart: true,
              bridge_ports: ["nic0"],
              cidr: "192.0.2.10/24",
            },
          ],
          changes: "+iface vmbr0",
          digest: "d1",
        },
      }),
      {
        [`PUT ${network}`]: {
          status: "started",
          upid: "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:srvreload:networking:root@pam:",
        },
      },
    );
    const user = setupUser();
    renderWithProviders(<PBSNetworkPanel pbsId={ID} />);
    await user.click(
      await screen.findByRole("button", { name: "Apply configuration" }),
    );
    expect(sent).not.toContain(`PUT ${network}`);
    expect(
      await screen.findByText(/may lose the connection/),
    ).toBeInTheDocument();
    await user.click(
      screen.getByRole("button", { name: "Apply configuration" }),
    );
    await vi.waitFor(() => {
      expect(sent).toContain(`PUT ${network}`);
    });
  });

  // A viewer may edit and remove none of them: the table ends at Comment, with
  // no empty column for the actions.
  it("keeps no actions column for a viewer", async () => {
    grantPermissions("view:pbs");
    stubApi(
      reads({
        [`/api/v1/pbs-servers/${ID}/node/network`]: {
          interfaces: [
            { name: "nic0", type: "eth", active: true, autostart: true },
          ],
          changes: "",
          digest: "d1",
        },
      }),
    );
    renderWithProviders(<PBSNetworkPanel pbsId={ID} />);

    await screen.findByText("nic0");
    expect(screen.getAllByRole("columnheader").at(-1)).toHaveTextContent(
      "Comment",
    );
  });
});

describe("PBS interface dialog", () => {
  it("a bond edit sends bond_mode with the changed hash policy and the read's digest", async () => {
    grantPermissions("view:pbs", "manage:pbs");
    const network = `/api/v1/pbs-servers/${ID}/node/network`;
    stubApi(
      reads({
        [network]: {
          interfaces: [
            {
              name: "bond0",
              type: "bond",
              active: true,
              autostart: true,
              slaves: ["nic0", "nic1"],
              bond_mode: "802.3ad",
              bond_xmit_hash_policy: "layer2",
            },
          ],
          changes: "",
          digest: "d1",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSNetworkPanel pbsId={ID} />);
    await user.click(await screen.findByRole("button", { name: "Edit bond0" }));
    await user.click(
      await screen.findByRole("combobox", { name: "Hash policy" }),
    );
    await user.click(await screen.findByRole("option", { name: "layer3+4" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await vi.waitFor(() => {
      expect(bodiesOf("PUT", `${network}/bond0`)).toEqual([
        {
          bond_xmit_hash_policy: "layer3+4",
          bond_mode: "802.3ad",
          digest: "d1",
        },
      ]);
    });
  });
});

describe("PBS interface dialog methods", () => {
  it("offers auto only for IPv6, and Remove for a physical interface too", async () => {
    grantPermissions("view:pbs", "manage:pbs", "delete:pbs");
    const network = `/api/v1/pbs-servers/${ID}/node/network`;
    stubApi(
      reads({
        [network]: {
          interfaces: [
            { name: "nic0", type: "eth", active: true, autostart: true },
          ],
          changes: "",
          digest: "d1",
        },
      }),
    );
    const user = setupUser();
    renderWithProviders(<PBSNetworkPanel pbsId={ID} />);
    expect(
      await screen.findByRole("button", { name: "Remove nic0" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Edit nic0" }));
    await user.click(
      await screen.findByRole("combobox", { name: "IPv4 method" }),
    );
    expect(
      await screen.findByRole("option", { name: "dhcp" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "auto" })).toBeNull();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("combobox", { name: "IPv6 method" }));
    expect(
      await screen.findByRole("option", { name: "auto" }),
    ).toBeInTheDocument();
  });
});
