import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { useAuthStore } from "@/stores/auth-store";
import type { StaffPortal } from "@/types/api";
import { toast } from "sonner";
import { GuestPortalTab } from "./GuestPortalTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const GRANTS = ["view", "execute", "console", "manage", "delete"].map(
  (a) => `${a}:vm`,
);

const identity = {
  stored: {
    name: "linux01",
    uid: "aaaaaaaa-1111",
    first_seen: "2026-12-01T00:00:00Z",
    type: "qemu",
  },
  current: {
    name: "linux02",
    uid: "bbbbbbbb-2222",
    created_at: "2026-12-10T00:00:00Z",
    type: "qemu",
  },
};

const PORTAL = "/api/v1/clusters/cluster-1/guests/100/portal";

// What a guest that is not handed over answers: the install's defaults ride along.
const notHandedOver = {
  handed_over: false,
  defaults: {
    snapshot_limit: 5,
    people_limit: 4,
    memory_snapshots: true,
    restore_limit: 3,
  },
};

const handedOver = (
  over: Partial<StaffPortal["machine"]> = {},
): StaffPortal => ({
  handed_over: true,
  machine: {
    id: "m1",
    name: "linux01",
    state: "available",
    suspended: false,
    snapshot_limit: 3,
    people_limit: 5,
    memory_snapshots: false,
    restore_limit: 3,
    restore_attention_at: null,
    created_at: "2026-12-01T00:00:00Z",
    ...over,
  },
  owner: {
    user_id: "u-owner",
    email: "alice@example.com",
    display_name: "Alice",
    status: "invited",
  },
  people: [
    {
      user_id: "u-bob",
      email: "bob@example.com",
      display_name: "",
      permissions: ["control.start"],
      status: "active",
    },
  ],
});

// The form asks first, naming the guest and the address.
async function confirmHandOver(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Hand over" }));
  const dialog = screen.getByRole("alertdialog");
  expect(dialog).toHaveTextContent("Hand over linux01?");
  await user.click(within(dialog).getByRole("button", { name: "Hand over" }));
}

function renderTab() {
  return renderWithProviders(
    <GuestPortalTab
      clusterId="cluster-1"
      vmid={100}
      guestName="linux01"
      kind="vm"
    />,
  );
}

beforeEach(() => {
  grantPermissions("manage:portal", ...GRANTS);
});

afterEach(() => {
  vi.unstubAllGlobals();
  useAuthStore.setState({ permissions: [], globalPermissions: [] });
});

describe("GuestPortalTab - not handed over", () => {
  it("prefills the limits from the portal defaults and hands over", async () => {
    const api = stubApi(
      { [PORTAL]: notHandedOver },
      { [`PUT ${PORTAL}`]: { ...handedOver(), mail: "sent" } },
    );
    const user = userEvent.setup();
    renderTab();

    await waitFor(() => {
      expect(screen.getByLabelText("Snapshots allowed")).toHaveValue(5);
    });
    expect(screen.getByLabelText("People allowed")).toHaveValue(4);
    await user.type(
      screen.getByLabelText("Owner's email"),
      "alice@example.com",
    );
    await confirmHandOver(user);

    await waitFor(() => {
      expect(api.writes()).toEqual([`PUT ${PORTAL}`]);
    });
    expect(bodiesOf("PUT", PORTAL)).toEqual([
      {
        owner_email: "alice@example.com",
        snapshot_limit: 5,
        people_limit: 4,
        memory_snapshots: true,
      },
    ]);
    // The defaults come on the guest's own read: no settings request.
    expect(api.sent.some((x) => x.includes("portal-admin"))).toBe(false);
  });

  it("sends nothing until the confirmation is answered", async () => {
    const api = stubApi({ [PORTAL]: notHandedOver });
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("Owner's email"),
      "alice@example.com",
    );
    await user.click(screen.getByRole("button", { name: "Hand over" }));
    expect(screen.getByRole("alertdialog")).toHaveTextContent(
      "alice@example.com",
    );
    expect(api.writes()).toEqual([]);
  });

  it("says nothing about mail when none was involved", async () => {
    stubApi(
      { [PORTAL]: notHandedOver },
      { [`PUT ${PORTAL}`]: { ...handedOver(), mail: "none" } },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("Owner's email"),
      "alice@example.com",
    );
    await confirmHandOver(user);
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  // The staff PUT's refusals that are not about a field, in our words.
  it.each([
    [
      429,
      "too_many_invites",
      "Too many invites in the last hour. Try again later.",
    ],
    [
      409,
      "conflict",
      "Someone changed this machine at the same time. Reload and try again.",
    ],
  ])("says what a %i %s means", async (status, error, sentence) => {
    stubApi(
      { [PORTAL]: notHandedOver },
      {
        [`PUT ${PORTAL}`]: () =>
          new Response(JSON.stringify({ error, message: "server words" }), {
            status,
            headers: { "Content-Type": "application/json" },
          }),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("Owner's email"),
      "alice@example.com",
    );
    await confirmHandOver(user);
    expect(await screen.findByRole("alert")).toHaveTextContent(sentence);
  });

  // A container with host access: the refusal names the risks and Hand over anyway sends the flag.
  it("asks before handing over a risky container, then resends acknowledged", async () => {
    let calls = 0;
    const api = stubApi(
      { [PORTAL]: notHandedOver },
      {
        [`PUT ${PORTAL}`]: () => {
          calls += 1;
          return calls === 1
            ? new Response(
                JSON.stringify({
                  error: "container_risks",
                  message: "server words",
                  risks: ["privileged", "host_mount"],
                }),
                {
                  status: 422,
                  headers: { "Content-Type": "application/json" },
                },
              )
            : new Response(JSON.stringify({ ...handedOver(), mail: "sent" }), {
                status: 200,
                headers: { "Content-Type": "application/json" },
              });
        },
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("Owner's email"),
      "alice@example.com",
    );
    await confirmHandOver(user);
    expect(
      await screen.findByText(/root inside it is root on the node/),
    ).toBeInTheDocument();
    expect(
      screen.getByText("It mounts a folder of the host."),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Hand over anyway" }));
    await waitFor(() => {
      expect(api.writes()).toEqual([`PUT ${PORTAL}`, `PUT ${PORTAL}`]);
    });
    const bodies = bodiesOf("PUT", PORTAL);
    expect(bodies[0]).not.toHaveProperty("acknowledge_risks");
    expect(bodies[1]).toMatchObject({
      owner_email: "alice@example.com",
      acknowledge_risks: true,
    });
  });

  it("shows a 422's details beside the fields they name", async () => {
    stubApi(
      { [PORTAL]: notHandedOver },
      {
        [`PUT ${PORTAL}`]: () =>
          new Response(
            JSON.stringify({
              error: "invalid_request",
              message: "Check the form.",
              details: {
                owner_email: "Not an address.",
                snapshot_limit: "At most 20.",
              },
            }),
            { status: 422, headers: { "Content-Type": "application/json" } },
          ),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(await screen.findByLabelText("Owner's email"), "x@y");
    await confirmHandOver(user);
    expect(await screen.findByText("Not an address.")).toBeInTheDocument();
    expect(screen.getByText("At most 20.")).toBeInTheDocument();
  });

  // The sentence after a handover or a change of owner, per what the mail did.
  it.each([
    ["sent", "Invite sent."],
    ["failed", "Added; the email could not be sent: use Resend."],
    ["skipped", "Added; mail is not set up, so no email was sent."],
  ])("says what a %s email was", async (mail, sentence) => {
    stubApi(
      { [PORTAL]: notHandedOver },
      { [`PUT ${PORTAL}`]: { ...handedOver(), mail } },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("Owner's email"),
      "alice@example.com",
    );
    await confirmHandOver(user);
    expect(await screen.findByRole("status")).toHaveTextContent(sentence);
  });

  it("explains a 409 invites_not_set_up and links to the settings", async () => {
    stubApi(
      { [PORTAL]: notHandedOver },
      {
        [`PUT ${PORTAL}`]: () =>
          new Response(
            JSON.stringify({ error: "invites_not_set_up", message: "x" }),
            { status: 409, headers: { "Content-Type": "application/json" } },
          ),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("Owner's email"),
      "alice@example.com",
    );
    await confirmHandOver(user);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("mail channel must be set");
    expect(
      within(alert).getByRole("link", { name: "Open the portal settings" }),
    ).toHaveAttribute("href", "/admin/portal");
  });
});

describe("GuestPortalTab - handed over", () => {
  it("shows each account's status and offers Resend to an invited one only", async () => {
    stubApi({ [PORTAL]: handedOver() });
    renderTab();
    expect(await screen.findByText("alice@example.com")).toBeInTheDocument();
    expect(screen.getByText("Invited")).toBeInTheDocument();
    expect(screen.getByText("Active")).toBeInTheDocument();
    expect(
      screen.getByRole("button", {
        name: "Resend invite to alice@example.com",
      }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", {
        name: "Resend invite to bob@example.com",
      }),
    ).not.toBeInTheDocument();
  });

  it("resends an invite", async () => {
    const api = stubApi(
      { [PORTAL]: handedOver() },
      { [`POST ${PORTAL}/users/u-owner/resend`]: { mail: "sent" } },
    );
    const user = userEvent.setup();
    renderTab();
    await user.click(
      await screen.findByRole("button", {
        name: "Resend invite to alice@example.com",
      }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Invite sent again.",
    );
    expect(api.writes()).toEqual([`POST ${PORTAL}/users/u-owner/resend`]);
  });

  // A state that holds access back says so; review also offers the confirm.
  it.each([
    [{ state: "unavailable" as const }, "not reachable through the portal"],
    [{ state: "review_needed" as const }, "does not look like the machine"],
    [{ suspended: true }, "Access is suspended"],
  ])("warns for %j", async (machine, text) => {
    stubApi({ [PORTAL]: handedOver(machine) });
    renderTab();
    expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
  });

  it("confirms the identity of a machine in review", async () => {
    const api = stubApi({
      [PORTAL]: { ...handedOver({ state: "review_needed" }), identity },
    });
    const user = userEvent.setup();
    renderTab();
    // Both guests side by side, so staff can tell whether it is the same one.
    expect(await screen.findByText("linux02")).toBeInTheDocument();
    expect(screen.getAllByText("linux01").length).toBeGreaterThan(0);
    await user.click(
      await screen.findByRole("button", {
        name: "Confirm it's the same machine",
      }),
    );
    const dialog = screen.getByRole("alertdialog");
    expect(dialog).toHaveTextContent("linux01");
    expect(dialog).toHaveTextContent("alice@example.com");
    expect(api.writes()).toEqual([]);
    await user.click(
      within(dialog).getByRole("button", {
        name: "Confirm it's the same machine",
      }),
    );
    await waitFor(() => {
      expect(api.writes()).toEqual([`POST ${PORTAL}/confirm-identity`]);
    });
    // What staff saw is what the server is asked to check.
    expect(bodiesOf("POST", `${PORTAL}/confirm-identity`)).toEqual([
      {
        expected_uid: "bbbbbbbb-2222",
        expected_created_at: "2026-12-10T00:00:00Z",
      },
    ]);
  });

  it.each([
    [false, "Suspend", "suspend"],
    [true, "Resume", "resume"],
  ])("with suspended=%s offers %s", async (suspended, label, path) => {
    const api = stubApi({ [PORTAL]: handedOver({ suspended }) });
    const user = userEvent.setup();
    renderTab();
    await user.click(await screen.findByRole("button", { name: label }));
    await waitFor(() => {
      expect(api.writes()).toEqual([`POST ${PORTAL}/${path}`]);
    });
  });

  it("saves edited limits without an owner", async () => {
    stubApi({ [PORTAL]: handedOver() }, { [`PUT ${PORTAL}`]: handedOver() });
    const user = userEvent.setup();
    renderTab();
    const input = await screen.findByLabelText("Snapshots allowed");
    await user.clear(input);
    await user.type(input, "8");
    const people = screen.getByLabelText("People allowed");
    await user.clear(people);
    await user.type(people, "0");
    await user.click(screen.getByRole("button", { name: "Save limits" }));
    await waitFor(() => {
      expect(bodiesOf("PUT", PORTAL)).toEqual([
        { snapshot_limit: 8, people_limit: 0, memory_snapshots: false },
      ]);
    });
  });

  // Each of these loses someone their access, so it asks first and sends
  // nothing until the dialog's own button is pressed.
  it.each([
    ["Detach", "DELETE", PORTAL],
    ["Remove bob@example.com", "DELETE", `${PORTAL}/users/u-bob`],
  ])("asks before %s", async (button, method, url) => {
    const api = stubApi({ [PORTAL]: handedOver() });
    const user = userEvent.setup();
    renderTab();
    await user.click(await screen.findByRole("button", { name: button }));
    expect(api.writes()).toEqual([]);
    const dialog = screen.getByRole("alertdialog");
    await user.click(
      within(dialog).getByRole("button", { name: /^(Detach|Remove)$/ }),
    );
    await waitFor(() => {
      expect(api.writes()).toEqual([`${method} ${url}`]);
    });
  });

  it("asks before changing the owner, then sends only the new address", async () => {
    const api = stubApi(
      { [PORTAL]: handedOver() },
      { [`PUT ${PORTAL}`]: { ...handedOver(), mail: "sent" } },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("New owner's email"),
      "carol@example.com",
    );
    await user.click(
      screen
        .getAllByRole("button", { name: "Change owner" })
        .at(0) as HTMLElement,
    );
    expect(api.writes()).toEqual([]);
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Change owner",
      }),
    );
    await waitFor(() => {
      expect(bodiesOf("PUT", PORTAL)).toEqual([
        { owner_email: "carol@example.com" },
      ]);
    });
    expect(await screen.findByRole("status")).toHaveTextContent("Invite sent.");
  });

  it("says so, and refetches, when the guest changed since it was shown", async () => {
    const api = stubApi(
      {
        [PORTAL]: { ...handedOver({ state: "review_needed" }), identity },
      },
      {
        [`POST ${PORTAL}/confirm-identity`]: () =>
          new Response(
            JSON.stringify({ error: "identity_changed", message: "x" }),
            {
              status: 409,
              headers: { "Content-Type": "application/json" },
            },
          ),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.click(
      await screen.findByRole("button", {
        name: "Confirm it's the same machine",
      }),
    );
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Confirm it's the same machine",
      }),
    );
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "The guest under this VMID changed since you looked. Review it again.",
      );
    });
    await waitFor(() => {
      expect(api.sent.filter((x) => x === `GET ${PORTAL}`).length).toBe(2);
    });
  });

  it("shows an owner named by their address once", async () => {
    const portal = handedOver();
    stubApi({
      [PORTAL]: {
        ...portal,
        owner: {
          user_id: "u-owner",
          email: "alice@example.com",
          display_name: "alice@example.com",
          status: "invited",
        },
      },
    });
    renderTab();
    expect(await screen.findAllByText("alice@example.com")).toHaveLength(1);
  });

  it("offers no Confirm when no guest holds the VMID now", async () => {
    stubApi({
      [PORTAL]: {
        ...handedOver({ state: "review_needed" }),
        identity: { ...identity, current: null },
      },
    });
    renderTab();
    await screen.findByText(/does not look like the machine/);
    expect(
      screen.queryByRole("button", { name: "Confirm it's the same machine" }),
    ).toBeNull();
  });

  // Granting is held to what the staff member holds: all five on the kind.
  it("holds the grant controls without view, execute, console, manage and delete", async () => {
    grantPermissions("manage:portal", "view:vm");
    stubApi({ [PORTAL]: handedOver() });
    renderTab();
    expect(await screen.findByLabelText("New owner's email")).toBeVisible();
    expect(screen.getByText(/need view, execute, console/)).toBeInTheDocument();
    expect(
      screen.getAllByRole("button", { name: "Change owner" }).at(0),
    ).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Add person" })).toBeNull();
  });
});

describe("GuestPortalTab - adding a person", () => {
  const USERS = `${PORTAL}/users`;

  it("adds a person with the boxes ticked and says what the email did", async () => {
    const api = stubApi(
      { [PORTAL]: handedOver() },
      { [`POST ${USERS}`]: { mail: "sent" } },
    );
    const user = userEvent.setup();
    renderTab();
    // The people there say what they hold, and the count reads against the limit.
    expect(await screen.findByText("Start")).toBeInTheDocument();
    expect(screen.getByText("1 of 5 allowed")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add person" }));
    const dialog = screen.getByRole("dialog");
    await user.type(
      within(dialog).getByLabelText("Email address"),
      "carol@example.com",
    );
    await user.click(within(dialog).getByLabelText("Take snapshots"));
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await waitFor(() => {
      expect(api.writes()).toEqual([`POST ${USERS}`]);
    });
    expect(bodiesOf("POST", USERS)).toEqual([
      {
        email: "carol@example.com",
        permissions: ["snapshot.create", "snapshot.read"],
        expected_owner_id: "u-owner",
      },
    ]);
    expect(await screen.findByRole("status")).toHaveTextContent("Invite sent.");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  // A container with host access: the refusal names the risks and Add anyway sends the flag.
  it("asks before giving a risky container's console, then adds acknowledged", async () => {
    grantPermissions(
      "manage:portal",
      ...["view", "execute", "console", "manage", "delete"].map(
        (a) => `${a}:container`,
      ),
    );
    let calls = 0;
    const api = stubApi(
      { [PORTAL]: handedOver() },
      {
        [`POST ${USERS}`]: () => {
          calls += 1;
          return new Response(
            JSON.stringify(
              calls === 1
                ? {
                    error: "container_risks",
                    message: "server words",
                    risks: ["privileged"],
                  }
                : { mail: "sent" },
            ),
            {
              status: calls === 1 ? 422 : 200,
              headers: { "Content-Type": "application/json" },
            },
          );
        },
      },
    );
    const user = userEvent.setup();
    renderWithProviders(
      <GuestPortalTab
        clusterId="cluster-1"
        vmid={100}
        guestName="linux01"
        kind="container"
      />,
    );
    await user.click(await screen.findByRole("button", { name: "Add person" }));
    const dialog = screen.getByRole("dialog");
    await user.type(
      within(dialog).getByLabelText("Email address"),
      "carol@example.com",
    );
    await user.click(within(dialog).getByLabelText("Open the console"));
    await user.click(within(dialog).getByRole("button", { name: "Add" }));
    expect(
      await within(dialog).findByText(/root inside it is root on the node/),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole("button", { name: "Add anyway" }),
    );

    await waitFor(() => {
      expect(api.writes()).toEqual([`POST ${USERS}`, `POST ${USERS}`]);
    });
    const bodies = bodiesOf("POST", USERS);
    expect(bodies[0]).not.toHaveProperty("acknowledge_risks");
    expect(bodies[1]).toEqual({
      email: "carol@example.com",
      permissions: ["control.console"],
      expected_owner_id: "u-owner",
      acknowledge_risks: true,
    });
  });

  it("holds Add person at the limit and says how to make room", async () => {
    stubApi({ [PORTAL]: handedOver({ people_limit: 1 }) });
    renderTab();
    expect(
      await screen.findByRole("button", { name: "Add person" }),
    ).toBeDisabled();
    expect(
      screen.getByText("Raise People allowed to add someone."),
    ).toBeInTheDocument();
  });
});
