import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, listOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { ClusterFirewallTab } from "./ClusterFirewallTab";

const CLUSTER = "c1";
const FW = `/api/v1/clusters/${CLUSTER}/firewall`;

// Two of everything, so a delete of the wrong row is caught.
const LISTS = {
  [`${FW}/rules`]: listOf([]),
  [`${FW}/aliases`]: listOf([
    { name: "net01", cidr: "192.0.2.0/25", comment: "" },
    { name: "net02", cidr: "192.0.2.128/25", comment: "" },
  ]),
  [`${FW}/ipset`]: listOf([
    { name: "set01", comment: "" },
    { name: "set02", comment: "" },
  ]),
  [`${FW}/ipset/set02/entries`]: listOf([
    { cidr: "192.0.2.0/24", comment: "" },
    { cidr: "192.0.2.77", nomatch: 1, comment: "" },
  ]),
  [`${FW}/groups`]: listOf([
    { group: "grp01", comment: "" },
    { group: "grp02", comment: "" },
  ]),
  [`${FW}/groups/grp02/rules`]: listOf([]),
};

let api: ReturnType<typeof stubApi>;

beforeEach(() => {
  grantPermissions("manage:network", "delete:network");
});

afterEach(() => {
  vi.unstubAllGlobals();
});

// Adding an alias, IP set, entry or security group takes manage:network, and
// deleting one delete:network, as every firewall delete does. A Viewer was
// offered them all.
describe("ClusterFirewallTab — what a role is offered", () => {
  it.each([
    { permissions: [], adds: false, deletes: false },
    { permissions: ["delete:network"], adds: false, deletes: true },
    { permissions: ["manage:network"], adds: true, deletes: false },
  ])(
    "with $permissions offers the adds: $adds, the deletes: $deletes",
    async ({ permissions, adds, deletes }) => {
      grantPermissions(...permissions);
      const user = await renderOnTab("Aliases");
      const seen: Record<string, boolean> = {};
      const look = (...names: string[]) => {
        for (const name of names) {
          seen[name] = screen.queryByRole("button", { name }) !== null;
        }
      };

      await screen.findByText("net01");
      look("Add alias", "Edit alias net01", "Delete alias net01");
      await user.click(screen.getByRole("button", { name: "IP sets" }));
      await user.click(await screen.findByText("set02"));
      await screen.findByText("192.0.2.0/24");
      look(
        "Add IP set",
        "Edit IP set set02",
        "Delete IPSet set02",
        "Add entry",
        "Edit entry 192.0.2.0/24",
        "Delete entry 192.0.2.0/24",
      );
      await user.click(screen.getByRole("button", { name: "Security groups" }));
      await screen.findByText("grp01");
      look(
        "Add group",
        "Edit security group grp01",
        "Delete security group grp01",
      );
      // A role that may do neither keeps no empty Actions column.
      expect(
        screen.queryByRole("columnheader", { name: "Actions" }) !== null,
      ).toBe(adds || deletes);

      expect(seen).toEqual(
        Object.fromEntries(
          Object.keys(seen).map((name) => [
            name,
            name.startsWith("Delete") ? deletes : adds,
          ]),
        ),
      );
    },
  );
});

// Selecting a group shows its rules below the list, as in Proxmox's Security
// Group panel, with the group editor's fields: a group's rules take no
// interface and no nested group (SecurityGroups.js, pve-firewall verify_rule).
it("lists a selected security group's rules, and Add rule there offers no interface or group", async () => {
  const user = await renderOnTab("Security groups");
  await user.click(await screen.findByText("grp02"));

  await waitFor(() => {
    expect(api.sent).toContain(`GET ${FW}/groups/grp02/rules`);
  });
  expect(
    screen.queryByRole("button", { name: "Insert security group" }),
  ).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Add rule" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByLabelText("Source")).toBeInTheDocument();
  expect(within(dialog).queryByLabelText("Interface")).not.toBeInTheDocument();
});

// A group's Edit reads the group list afresh and sends that list's digest. A
// rename asks first: Proxmox re-saves every node's and guest's firewall file
// to rename the group in their rules (Groups.pm).
it("renames a security group, once confirmed, with the digest of the list it read", async () => {
  api = stubApi({
    ...LISTS,
    [`${FW}/groups`]: listOf([
      { group: "grp01", comment: "", digest: "g1" },
      { group: "grp02", comment: "web", digest: "g1" },
    ]),
  });
  const user = userEvent.setup();
  renderWithProviders(<ClusterFirewallTab clusterId={CLUSTER} />);
  await user.click(
    await screen.findByRole("button", { name: "Security groups" }),
  );
  await user.click(
    await screen.findByRole("button", { name: "Edit security group grp02" }),
  );
  const dialog = await screen.findByRole("dialog");
  const name = await within(dialog).findByLabelText("Name");
  await user.clear(name);
  await user.type(name, "grp03");
  expect(dialog).toHaveTextContent(
    "Proxmox renames the group in every rule that uses it.",
  );
  await user.click(within(dialog).getByRole("button", { name: "Save" }));
  const confirm = await screen.findByRole("alertdialog");
  expect(confirm).toHaveTextContent("dropping comment lines");
  expect(api.writes()).toEqual([]);
  await user.click(
    within(confirm).getByRole("button", { name: "Rename group" }),
  );

  await waitFor(() => {
    expect(bodiesOf("PUT", `${FW}/groups/grp02`)).toEqual([
      { rename: "grp03", comment: "web", digest: "g1" },
    ]);
  });
});

// An entry is an address with nomatch and a comment, as in Proxmox's IP set
// editor; the add sent the address alone.
it("adds an IP set entry with its nomatch and comment", async () => {
  const user = await renderOnTab("IP sets");
  await user.click(await screen.findByText("set02"));
  await user.click(await screen.findByRole("button", { name: "Add entry" }));
  const dialog = await screen.findByRole("dialog");
  await user.type(within(dialog).getByLabelText("IP/CIDR"), "192.0.2.10");
  await user.click(within(dialog).getByLabelText("nomatch"));
  await user.type(within(dialog).getByLabelText("Comment"), "lab");
  await user.click(within(dialog).getByRole("button", { name: "Add" }));

  await waitFor(() => {
    expect(bodiesOf("POST", `${FW}/ipset/set02/entries`)).toEqual([
      { cidr: "192.0.2.10", nomatch: 1, comment: "lab" },
    ]);
  });
});

// Renaming the selected IP set moves the selection with it, so its entries
// stay on show and their actions address the set by its new name: Proxmox
// lower-cases it, and the old name's entries are never read again (a 502).
it("keeps a renamed IP set selected under its new name", async () => {
  let renamed = false;
  const answer = (body: unknown) => () =>
    new Response(JSON.stringify(body), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  api = stubApi(
    {
      ...LISTS,
      [`${FW}/ipset`]: () =>
        answer(
          listOf([
            { name: "set01", comment: "" },
            { name: renamed ? "set03" : "set02", comment: "" },
          ]),
        )(),
      [`${FW}/ipset/set03/entries`]: listOf([]),
    },
    {
      [`PUT ${FW}/ipset/set02`]: () => {
        renamed = true;
        return answer({ status: "ok" })();
      },
    },
  );
  const user = userEvent.setup();
  renderWithProviders(<ClusterFirewallTab clusterId={CLUSTER} />);
  await user.click(await screen.findByRole("button", { name: "IP sets" }));
  await user.click(await screen.findByText("set02"));
  await user.click(
    await screen.findByRole("button", { name: "Edit IP set set02" }),
  );
  const dialog = await screen.findByRole("dialog");
  await user.clear(within(dialog).getByLabelText("Name"));
  await user.type(within(dialog).getByLabelText("Name"), "Set03");
  await user.click(within(dialog).getByRole("button", { name: "Save" }));

  await waitFor(() => {
    expect(api.sent).toContain(`GET ${FW}/ipset/set03/entries`);
  });
  expect(
    api.sent.filter((r) => r === `GET ${FW}/ipset/set02/entries`),
  ).toHaveLength(1);
});

// A deleted group's rules card goes with it: the group's rules are never read
// again (a 502 and a console error).
it("drops a deleted security group's rules card without reading them again", async () => {
  api = stubApi(LISTS, {
    [`DELETE ${FW}/groups/grp02`]: () =>
      new Response(JSON.stringify({ status: "ok" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
  });
  const user = userEvent.setup();
  renderWithProviders(<ClusterFirewallTab clusterId={CLUSTER} />);
  await user.click(
    await screen.findByRole("button", { name: "Security groups" }),
  );
  await user.click(await screen.findByText("grp02"));
  await waitFor(() => {
    expect(api.sent).toContain(`GET ${FW}/groups/grp02/rules`);
  });
  await user.click(
    await screen.findByRole("button", { name: "Delete security group grp02" }),
  );
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Delete group",
    }),
  );
  await waitFor(() => {
    expect(api.sent).toContain(`DELETE ${FW}/groups/grp02`);
  });
  await waitFor(() => {
    expect(screen.queryByText(/Rules in/)).not.toBeInTheDocument();
  });
  expect(
    api.sent.filter((r) => r === `GET ${FW}/groups/grp02/rules`),
  ).toHaveLength(1);
});

async function renderOnTab(tab: string) {
  api = stubApi(LISTS);
  const user = userEvent.setup();
  renderWithProviders(<ClusterFirewallTab clusterId={CLUSTER} />);
  await user.click(await screen.findByRole("button", { name: tab }));
  return user;
}

type User = ReturnType<typeof userEvent.setup>;

/**
 * The three things every site must do: the button only asks (naming the
 * item), Cancel sends nothing, and the confirm button sends exactly `request`.
 */
async function expectConfirmedDelete(
  user: User,
  opts: {
    button: string;
    heading: string;
    text: string;
    confirm: string;
    request: string;
    /** Run after every step, open and closed: what must stay true throughout. */
    invariant?: () => void;
  },
) {
  const invariant = opts.invariant ?? (() => undefined);
  await user.click(await screen.findByRole("button", { name: opts.button }));
  let dialog = await screen.findByRole("alertdialog");
  expect(
    within(dialog).getByRole("heading", { name: opts.heading }),
  ).toBeInTheDocument();
  expect(dialog).toHaveTextContent(opts.text);
  expect(api.writes()).toEqual([]);
  invariant();

  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  await waitFor(() => {
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });
  expect(api.writes()).toEqual([]);
  invariant();

  await user.click(screen.getByRole("button", { name: opts.button }));
  dialog = await screen.findByRole("alertdialog");
  expect(api.writes()).toEqual([]);
  invariant();
  await user.click(within(dialog).getByRole("button", { name: opts.confirm }));
  await waitFor(() => {
    expect(api.writes()).toEqual([opts.request]);
  });
  invariant();
}

describe("ClusterFirewallTab — every delete asks first", () => {
  it("alias", async () => {
    const user = await renderOnTab("Aliases");
    await expectConfirmedDelete(user, {
      button: "Delete alias net02",
      heading: "Delete alias net02?",
      text: "Proxmox removes the alias net02 (192.0.2.128/25) from the cluster firewall at once, without checking whether a rule or IP set still refers to it.",
      confirm: "Delete alias",
      request: `DELETE ${FW}/aliases/net02`,
    });
  });

  it("IP set", async () => {
    const user = await renderOnTab("IP sets");
    await expectConfirmedDelete(user, {
      button: "Delete IPSet set02",
      heading: "Delete IP set set02?",
      text: "Proxmox deletes the IP set set02 only if it has no entries left",
      confirm: "Delete IP set",
      request: `DELETE ${FW}/ipset/set02`,
      // Neither the button nor the dialog's own clicks select the row they
      // sit over (a row click opens its entries card, as the next test
      // relies on). Checked after every step: two clicks toggle it back.
      invariant: () => {
        expect(screen.queryByText(/Entries in/)).not.toBeInTheDocument();
      },
    });
  });

  it("IP set entry", async () => {
    const user = await renderOnTab("IP sets");
    await user.click(await screen.findByText("set02"));
    await expectConfirmedDelete(user, {
      button: "Delete entry 192.0.2.0/24",
      heading: "Remove 192.0.2.0/24 from IP set set02?",
      text: "Unless another entry of the set covers them, addresses in 192.0.2.0/24 stop matching set02 and the rules that use it.",
      confirm: "Remove entry",
      request: `DELETE ${FW}/ipset/set02/entries/192.0.2.0%2F24`,
      invariant: () => {
        expect(screen.queryByText(/lifts the exclusion/)).toBeNull();
      },
    });
  });

  // A nomatch entry is an exclusion: removing it makes the set match MORE.
  it("nomatch IP set entry", async () => {
    const user = await renderOnTab("IP sets");
    await user.click(await screen.findByText("set02"));
    await expectConfirmedDelete(user, {
      button: "Delete entry 192.0.2.77",
      heading: "Remove !192.0.2.77 from IP set set02?",
      text: "This nomatch entry excludes 192.0.2.77 from set02. Removing it lifts the exclusion: addresses in 192.0.2.77 that another entry covers start matching the set and its rules.",
      confirm: "Remove entry",
      request: `DELETE ${FW}/ipset/set02/entries/192.0.2.77`,
      invariant: () => {
        expect(screen.queryByText(/stop matching/)).not.toBeInTheDocument();
      },
    });
  });

  it("security group", async () => {
    const user = await renderOnTab("Security groups");
    await expectConfirmedDelete(user, {
      button: "Delete security group grp02",
      heading: "Delete security group grp02?",
      text: "Proxmox deletes the security group grp02 only if it has no rules left — delete its rules first. It does not check whether any rule still refers to the group.",
      confirm: "Delete group",
      request: `DELETE ${FW}/groups/grp02`,
    });
  });
});

// An alias's or an entry's delete sends the digest of the list it was listed
// in, so Proxmox refuses it once that list changed (decision 8).
it.each([
  {
    tab: "Aliases",
    set: null,
    button: "Delete alias net02",
    confirm: "Delete alias",
    request: `DELETE ${FW}/aliases/net02?digest=a1`,
  },
  {
    tab: "IP sets",
    set: "set02",
    button: "Delete entry 192.0.2.0/24",
    confirm: "Remove entry",
    request: `DELETE ${FW}/ipset/set02/entries/192.0.2.0%2F24?digest=e1`,
  },
])(
  "$button sends the listed digest",
  async ({ tab, set, button, confirm, request }) => {
    api = stubApi({
      ...LISTS,
      [`${FW}/aliases`]: listOf([
        { name: "net02", cidr: "192.0.2.128/25", comment: "", digest: "a1" },
      ]),
      [`${FW}/ipset/set02/entries`]: listOf([
        { cidr: "192.0.2.0/24", comment: "", digest: "e1" },
      ]),
    });
    const user = userEvent.setup();
    renderWithProviders(<ClusterFirewallTab clusterId={CLUSTER} />);
    await user.click(await screen.findByRole("button", { name: tab }));
    if (set !== null) await user.click(await screen.findByText(set));
    await user.click(await screen.findByRole("button", { name: button }));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: confirm }));

    await waitFor(() => {
      expect(api.writes()).toEqual([request]);
    });
  },
);

// Radix alone left focus on <body> after every one of these: the row's Delete
// button opened the confirmation by state, then went with its row.
describe("ClusterFirewallTab — focus after a delete", () => {
  it("puts focus on the Aliases tab panel once the deleted alias's row has gone", async () => {
    const reads: Record<string, unknown> = { ...LISTS };
    const net01 = { name: "net01", cidr: "192.0.2.0/25", comment: "" };
    const net02 = { name: "net02", cidr: "192.0.2.128/25", comment: "" };
    // Read back without net02 once it has been deleted.
    Object.defineProperty(reads, `${FW}/aliases`, {
      enumerable: true,
      get: () =>
        listOf(
          api.writes().includes(`DELETE ${FW}/aliases/net02`)
            ? [net01]
            : [net01, net02],
        ),
    });
    api = stubApi(reads);
    const user = userEvent.setup();
    renderWithProviders(<ClusterFirewallTab clusterId={CLUSTER} />);
    await user.click(await screen.findByRole("button", { name: "Aliases" }));
    await user.click(
      await screen.findByRole("button", { name: "Delete alias net02" }),
    );
    const dialog = await screen.findByRole("alertdialog");

    await user.click(
      within(dialog).getByRole("button", { name: "Delete alias" }),
    );

    await waitFor(() => {
      expect(
        screen.queryByRole("button", { name: "Delete alias net02" }),
      ).not.toBeInTheDocument();
    });
    await waitFor(() => {
      expect(document.activeElement).toBe(
        screen.getByRole("tabpanel", { name: "Aliases" }),
      );
    });
  });
});
