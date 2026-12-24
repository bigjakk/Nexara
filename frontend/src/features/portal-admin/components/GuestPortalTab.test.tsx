import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { grantPermissions } from "@/test/permissions";
import { formatExactDateTime } from "@/lib/format";
import { useAuthStore } from "@/stores/auth-store";
import type { StaffPortal, StaffPortalRestore } from "@/types/api";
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
    backup_limit: 4,
    denied_permissions: ["activity.read"],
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
    backup_limit: 4,
    denied_permissions: [],
    backup_schedule: "weekly",
    backup_weekday: 1,
    backup_hour: 3,
    backup_next_at: "2026-12-21T03:07:00Z",
    restore_attention_at: null,
    tenure_started_at: "2026-12-01T09:30:00Z",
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

function renderTab(kind: "vm" | "container" = "vm") {
  return renderWithProviders(
    <GuestPortalTab
      clusterId="cluster-1"
      vmid={100}
      guestName="linux01"
      kind={kind}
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
        restore_limit: 3,
        backup_limit: 4,
        denied_permissions: ["activity.read"],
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

  it("offers an active account a password reset link and sends it", async () => {
    const api = stubApi(
      { [PORTAL]: handedOver() },
      { [`POST ${PORTAL}/users/u-bob/password-reset`]: { mail: "sent" } },
    );
    const user = userEvent.setup();
    renderTab();
    await user.click(
      await screen.findByRole("button", {
        name: "Send a password reset link to bob@example.com",
      }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Password reset link sent.",
    );
    expect(api.writes()).toEqual([`POST ${PORTAL}/users/u-bob/password-reset`]);
    // An invited account has no password to reset: Resend is its link.
    expect(
      screen.queryByRole("button", {
        name: "Send a password reset link to alice@example.com",
      }),
    ).not.toBeInTheDocument();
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

  // What is off is not sent unless it was edited: a stale tab would turn it back on.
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
    const restores = screen.getByLabelText("Restores a day");
    await user.clear(restores);
    await user.type(restores, "6");
    const kept = screen.getByLabelText("Backups kept");
    expect(kept).toHaveValue(4);
    expect(
      screen.getByText(/Weekly on Monday at 03:07 UTC/),
    ).toBeInTheDocument();
    await user.clear(kept);
    await user.type(kept, "7");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(bodiesOf("PUT", PORTAL)).toEqual([
        {
          snapshot_limit: 8,
          people_limit: 0,
          memory_snapshots: false,
          restore_limit: 6,
          backup_limit: 7,
        },
      ]);
    });
  });

  it("turns a whole area or one action off for the customer, and holds the limits that go with it", async () => {
    stubApi({ [PORTAL]: handedOver() }, { [`PUT ${PORTAL}`]: handedOver() });
    const user = userEvent.setup();
    renderTab();
    await user.click(await screen.findByRole("switch", { name: "Backups" }));
    await user.click(screen.getByRole("checkbox", { name: "Take snapshots" }));
    expect(screen.queryByRole("checkbox", { name: "Make backups" })).toBeNull();
    for (const limit of [
      "Backups kept",
      "Restores a day",
      "Snapshots allowed",
    ]) {
      expect(screen.getByLabelText(limit)).toBeDisabled();
    }
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(bodiesOf("PUT", PORTAL)).toMatchObject([
        {
          denied_permissions: [
            "snapshot.create",
            "backup.read",
            "backup.create",
            "backup.restore",
            "backup.delete",
          ],
          backup_limit: 4,
        },
      ]);
    });
  });

  it("says a customer's schedule does not run while making backups is off", async () => {
    stubApi({
      [PORTAL]: handedOver({ denied_permissions: ["backup.create"] }),
    });
    renderTab();
    expect(
      await screen.findByText(/03:07 UTC, not running while backups are off/),
    ).toBeInTheDocument();
  });

  // An owner change's 409s that are not about a field, in our words.
  it.each([
    ["restore_running", "A restore is running on this machine"],
    [
      "identity_changed",
      "The guest under this VMID changed since you looked. Review it again.",
    ],
  ])("says what a 409 %s on an owner change means", async (error, sentence) => {
    stubApi(
      { [PORTAL]: handedOver() },
      {
        [`PUT ${PORTAL}`]: () =>
          new Response(JSON.stringify({ error, message: "server words" }), {
            status: 409,
            headers: { "Content-Type": "application/json" },
          }),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.type(
      await screen.findByLabelText("New owner's email"),
      "carol@example.com",
    );
    await user.click(
      screen.getAllByRole("button", { name: "Change owner" })[0] as HTMLElement,
    );
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Change owner",
      }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(sentence);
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
      { [PORTAL]: handedOver({ denied_permissions: ["snapshot.delete"] }) },
      { [`POST ${USERS}`]: { mail: "sent" } },
    );
    const user = userEvent.setup();
    renderTab();
    // The people there say what they hold, and the count reads against the limit.
    expect(
      await screen.findByText("Start", { selector: "div" }),
    ).toBeInTheDocument();
    expect(screen.getByText("1 of 5 allowed")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add person" }));
    const dialog = screen.getByRole("dialog");
    await user.type(
      within(dialog).getByLabelText("Email address"),
      "carol@example.com",
    );
    // What is off for the machine can't be given to anyone.
    expect(within(dialog).getByLabelText("Delete snapshots")).toBeDisabled();
    expect(
      within(dialog).getByText("Turned off for this guest."),
    ).toBeInTheDocument();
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

describe("GuestPortalTab - restores", () => {
  const restore = (
    over: Partial<StaffPortalRestore> = {},
  ): StaffPortalRestore => ({
    id: "r2",
    state: "failed",
    outcome: "failed_empty",
    backup_time: "2026-12-10T10:00:00Z",
    created_at: "2026-12-11T10:00:00Z",
    finished_at: "2026-12-11T10:05:00Z",
    volid: "store01:backup/vm/100/2026-12-10T10:00:00Z",
    ...over,
  });
  const flagged = (restores: StaffPortalRestore[]): StaffPortal => ({
    ...handedOver({ restore_attention_at: "2026-12-11T10:05:00Z" }),
    restores,
  });
  const RESOLVE = `${PORTAL}/restores/r2/resolve`;
  const answer = (status: number, body: unknown) => () =>
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    });

  // Resolve meets a 409 firewall_differs; Put the firewall back, confirmed, is answered by then.
  async function putFirewallBack(then: () => Response) {
    let calls = 0;
    stubApi(
      { [PORTAL]: flagged([restore()]) },
      {
        [`POST ${RESOLVE}`]: () =>
          calls++ === 0
            ? answer(409, { error: "firewall_differs", message: "x" })()
            : then(),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.click(await screen.findByRole("button", { name: "Resolve" }));
    await user.click(
      await screen.findByRole("button", { name: "Put the firewall back" }),
    );
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Put the firewall back",
      }),
    );
  }

  it("lists the restores and flags the machine that needs attention", async () => {
    stubApi({
      [PORTAL]: flagged([
        restore(),
        restore({ id: "r1", outcome: "restored", state: "done" }),
      ]),
    });
    renderTab();
    const box = (await screen.findByText("Needs attention")).closest(
      "div",
    ) as HTMLElement;
    expect(box).toHaveTextContent("Failed, the machine has no disks now");
    expect(
      screen.getByRole("heading", { name: "Restores" }),
    ).toBeInTheDocument();
    expect(
      screen.getAllByText("store01:backup/vm/100/2026-12-10T10:00:00Z"),
    ).toHaveLength(2);
  });

  it("resolves the newest restore, and resends with the firewall after a 409", async () => {
    grantPermissions("manage:portal", ...GRANTS, "manage:network");
    await putFirewallBack(
      answer(200, { resolved: true, firewall_restored: true }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", RESOLVE)).toEqual([
        {},
        { restore_firewall: true },
      ]);
    });
    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(
        "Firewall put back and restore resolved.",
      );
    });
  });

  it("offers Put the firewall back only with manage:network", async () => {
    grantPermissions("manage:portal", ...GRANTS);
    stubApi(
      { [PORTAL]: flagged([restore()]) },
      {
        [`POST ${RESOLVE}`]: answer(409, {
          error: "firewall_differs",
          message: "x",
        }),
      },
    );
    const user = userEvent.setup();
    renderTab();
    await user.click(await screen.findByRole("button", { name: "Resolve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Someone allowed to change the firewall",
    );
    expect(
      screen.queryByRole("button", { name: "Put the firewall back" }),
    ).not.toBeInTheDocument();
  });

  // The firewall goes back only onto the machine handed over and confirmed (409 identity_changed).
  it("says so when the guest is not confirmed as the machine handed over", async () => {
    grantPermissions("manage:portal", ...GRANTS, "manage:network");
    await putFirewallBack(
      answer(409, { error: "identity_changed", message: "server words" }),
    );
    expect(
      await screen.findByText(/^The firewall was not put back: the guest/),
    ).toHaveAttribute("role", "alert");
  });

  it("describes the restore that set the flag while a retry is open", async () => {
    stubApi({
      [PORTAL]: flagged([
        restore({
          id: "r3",
          state: "running",
          outcome: "",
          finished_at: null,
          volid: "store01:backup/vm/100/retry",
        }),
        restore(),
      ]),
    });
    renderTab();
    const box = (await screen.findByText("Needs attention")).closest(
      "div",
    ) as HTMLElement;
    expect(box).toHaveTextContent("Failed, the machine has no disks now");
    expect(box).not.toHaveTextContent("store01:backup/vm/100/retry");
  });

  const onContainers = GRANTS.map((g) => g.replace(":vm", ":container"));
  const lost = (over: Partial<StaffPortalRestore>): StaffPortal => ({
    ...handedOver({
      state: "unavailable",
      restore_attention_at: "2026-12-11T10:05:00Z",
    }),
    restores: [restore({ outcome: "failed_gone", ...over })],
  });

  it.each([
    ["failed_gone", /^Proxmox removed this container/],
    ["failed_unknown", /^A customer's restore of this container did not/],
  ] as const)(
    "says how a container that is not there comes back, and why Resolve waits for it (%s)",
    async (outcome, callout) => {
      grantPermissions("manage:portal", ...onContainers);
      stubApi(
        // Another container is on the VMID, which is not it either.
        { [PORTAL]: { ...lost({ outcome, storage: "store02" }), identity } },
        {
          [`POST ${RESOLVE}`]: answer(409, {
            error: "restore_first",
            message: "Restore a backup to VMID 100 first.",
          }),
        },
      );
      const user = userEvent.setup();
      const { unmount } = renderTab("container");
      expect(await screen.findByText(callout)).toBeInTheDocument();
      expect(screen.queryByText(/a cluster that is down/)).toBeNull();
      expect(
        screen.getByText(
          /own backups to VMID 100 with Unique off.+ on the storage store02\.$/,
        ),
      ).toBeInTheDocument();
      expect(
        screen.getByText(
          `Use a backup taken after ${formatExactDateTime("2026-12-01T09:30:00Z")}: an older one can hold an earlier owner's files.`,
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText(/^Resolving gives the customer/)).toBeNull();
      await user.click(screen.getByRole("button", { name: "Resolve" }));
      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Restore a backup to VMID 100 first.",
      );
      unmount();

      // Resolving it hands the customer a container, so it takes what a handover takes.
      grantPermissions("manage:portal", "view:container", "manage:container");
      renderTab("container");
      expect(
        await screen.findByText(/^Resolving gives the customer/),
      ).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Resolve" })).toBeNull();
    },
  );

  it("names the settings that differ and the container's risks before it is given back, and keeps the yes for the firewall", async () => {
    grantPermissions("manage:portal", ...onContainers, "manage:network");
    const answers = [
      answer(409, {
        error: "settings_differ",
        message: "x",
        settings: ["memory", "net0"],
        risks: ["host_mount"],
      }),
      answer(409, { error: "firewall_differs", message: "x" }),
      answer(200, { resolved: true, firewall_restored: true }),
    ];
    // Staff restored it: the container handed over is on the VMID again.
    const back = { ...identity.current, uid: identity.stored.uid };
    stubApi(
      { [PORTAL]: { ...lost({}), identity: { ...identity, current: back } } },
      { [`POST ${RESOLVE}`]: () => (answers.shift() ?? answer(500, {}))() },
    );
    const user = userEvent.setup();
    renderTab("container");
    expect(await screen.findByText(/^Look at the container/)).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Resolve" }));
    expect(await screen.findByRole("alertdialog")).toHaveTextContent(
      "These settings are not as they were before the restore: memory, net0. The customer gets the container as it is now. It mounts a folder of the host.",
    );
    await user.click(screen.getByRole("button", { name: "Resolve anyway" }));
    await user.click(
      await screen.findByRole("button", { name: "Put the firewall back" }),
    );
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Put the firewall back",
      }),
    );
    await waitFor(() => {
      expect(bodiesOf("POST", RESOLVE)).toEqual([
        {},
        { accept_settings: ["memory", "net0"] },
        { restore_firewall: true, accept_settings: ["memory", "net0"] },
      ]);
    });
  });

  it("holds Resolve while the newest restore is open", async () => {
    stubApi({
      [PORTAL]: flagged([
        restore({ state: "running", outcome: "", finished_at: null }),
      ]),
    });
    renderTab();
    expect(
      await screen.findByRole("button", { name: "Resolve" }),
    ).toBeDisabled();
    expect(
      screen.getByText(/A restore is running\. Resolve it/),
    ).toBeInTheDocument();
  });
});
