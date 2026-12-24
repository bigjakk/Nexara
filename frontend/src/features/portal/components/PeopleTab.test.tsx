import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { createAppQueryClient } from "@/test/app-query-client";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import type { PortalPeople } from "@/types/api";
import { ALL_PERMISSIONS, detail, member } from "../portal.fixtures";
import { PeopleTab } from "./PeopleTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());
let mobile = false;
vi.mock("@/hooks/useIsMobile", () => ({ useIsMobile: () => mobile }));

const M = "/api/v1/portal/machines/m1";
const URL = `${M}/users`;
const machine = detail({ permissions: ALL_PERMISSIONS });
const people = (
  items = [
    member({
      id: "u1",
      email: "owner@example.com",
      is_owner: true,
      can_manage: false,
      permissions: ALL_PERMISSIONS,
    }),
    member(),
  ],
  over: Partial<PortalPeople> = {},
): PortalPeople => ({ items, limit: 20, invites_ready: true, ...over });
const refusal = (error: string) => () =>
  new Response(JSON.stringify({ error, message: "node pve-01 said no" }), {
    status: 409,
    headers: { "Content-Type": "application/json" },
  });

afterEach(() => {
  mobile = false;
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("PeopleTab", () => {
  it("lists the owner first, with status and a summary, and manages only who can be managed", async () => {
    stubApi({ [URL]: people() });
    renderWithProviders(<PeopleTab machine={machine} />);

    expect(await screen.findByText("owner@example.com")).toBeInTheDocument();
    expect(screen.getByText("Owner")).toBeInTheDocument();
    expect(screen.getByText("Everything")).toBeInTheDocument();
    expect(screen.getByText("Active")).toBeInTheDocument();
    // snapshot.read is implied by snapshot.create: one name, not both.
    expect(screen.getByText("Start, Take snapshots")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Edit" })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "Remove" })).toHaveLength(1);
  });

  // Staff can turn an action off for the whole machine: the owner lacks it too.
  it("says the owner holds what the provider allows, and why a box is locked", async () => {
    const held = ALL_PERMISSIONS.filter((p) => p !== "backup.create");
    const [owner, bob] = people().items;
    stubApi({
      [URL]: people([
        { ...(owner ?? member()), permissions: held },
        bob ?? member(),
      ]),
    });
    const user = userEvent.setup();
    renderWithProviders(
      <PeopleTab machine={{ ...machine, permissions: held }} />,
    );
    expect(
      await screen.findByText("Everything your provider allows"),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Invite someone" }));
    expect(
      screen.getByText("Turned off by your provider."),
    ).toBeInTheDocument();
  });

  it("explains why Invite is off when invites are not ready", async () => {
    stubApi({ [URL]: people(undefined, { invites_ready: false }) });
    renderWithProviders(<PeopleTab machine={machine} />);
    expect(
      await screen.findByRole("button", { name: "Invite someone" }),
    ).toBeDisabled();
    expect(
      screen.getByText("Invites aren't set up yet: ask your provider."),
    ).toBeInTheDocument();
  });

  it.each([
    [0, "Your provider has turned off invites for this machine."],
    [1, "This machine already has the most people it can."],
  ])("turns Invite off, with a note, at a limit of %i", async (limit, note) => {
    stubApi({ [URL]: people(undefined, { limit }) });
    renderWithProviders(<PeopleTab machine={machine} />);
    expect(
      await screen.findByRole("button", { name: "Invite someone" }),
    ).toBeDisabled();
    expect(screen.getByText(note)).toBeInTheDocument();
  });

  it("ticks and locks implied boxes, and disables boxes the caller does not hold", async () => {
    stubApi({ [URL]: people() });
    const user = userEvent.setup({ delay: null });
    const held = ALL_PERMISSIONS.filter((p) => p !== "snapshot.delete");
    renderWithProviders(
      <PeopleTab machine={{ ...machine, permissions: held }} />,
    );
    await user.click(
      await screen.findByRole("button", { name: "Invite someone" }),
    );

    const read = screen.getByRole("checkbox", { name: "See snapshots" });
    expect(read).not.toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "Take snapshots" }));
    expect(read).toBeChecked();
    expect(read).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: "Take snapshots" }));
    expect(read).toBeEnabled();
    expect(
      screen.getByRole("checkbox", { name: "Delete snapshots" }),
    ).toBeDisabled();
  });

  it.each([
    ["vm", false],
    ["container", true],
  ] as const)(
    "on a %s the console box warns about a root shell: %s",
    async (kind, warns) => {
      stubApi({ [URL]: people() });
      const user = userEvent.setup({ delay: null });
      renderWithProviders(<PeopleTab machine={{ ...machine, kind }} />);
      await user.click(
        await screen.findByRole("button", { name: "Invite someone" }),
      );
      const shell = screen.queryByText(
        "This opens a root shell with no login.",
      );
      expect(shell !== null).toBe(warns);
      // A container has no password to reset.
      expect(
        screen.queryByRole("checkbox", { name: "Reset passwords" }) !== null,
      ).toBe(kind === "vm");
    },
  );

  it("invites with the closure of the chosen boxes", async () => {
    stubApi(
      { [URL]: people() },
      { [`POST ${URL}`]: { person: member(), mail: "sent" } },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PeopleTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Invite someone" }),
    );
    await user.type(screen.getByLabelText("Email address"), "bob@example.com");
    await user.click(screen.getByRole("checkbox", { name: "Roll back" }));
    await user.click(screen.getByRole("button", { name: "Send invite" }));

    expect(bodiesOf("POST", URL)).toEqual([
      {
        email: "bob@example.com",
        permissions: ["snapshot.rollback", "snapshot.read"],
      },
    ]);
    await vi.waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith("Invite sent.");
    });
  });

  it("edits a person's permissions through the same dialog", async () => {
    stubApi({ [URL]: people() }, { [`PUT ${URL}/u2`]: member() });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PeopleTab machine={machine} />);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    expect(screen.queryByLabelText("Email address")).toBeNull();
    expect(screen.getByRole("checkbox", { name: "Start" })).toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "Start" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(bodiesOf("PUT", `${URL}/u2`)).toEqual([
      { permissions: ["snapshot.read", "snapshot.create"] },
    ]);
  });

  it("removes after a confirmation", async () => {
    const stub = stubApi({ [URL]: people() });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PeopleTab machine={machine} />);
    await user.click(await screen.findByRole("button", { name: "Remove" }));
    expect(stub.writes()).toEqual([]);
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Remove",
      }),
    );
    expect(stub.writes()).toEqual([`DELETE ${URL}/u2`]);
  });

  it("offers Resend to invited people only", async () => {
    const stub = stubApi(
      {
        [URL]: people([
          member({ status: "invited" }),
          member({ id: "u3", email: "carol@example.com" }),
        ]),
      },
      { [`POST ${URL}/u2/resend`]: { mail: "sent" } },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PeopleTab machine={machine} />);
    const resend = await screen.findAllByRole("button", {
      name: "Resend invite",
    });
    expect(resend).toHaveLength(1);
    await user.click(resend[0] as HTMLElement);
    expect(stub.writes()).toEqual([`POST ${URL}/u2/resend`]);
  });

  it.each([
    ["not_grantable", "You can only give permissions you hold."],
    ["too_many_people", "This machine already has the most people it can."],
    ["already_member", "That person already has access."],
    ["invites_not_ready", "Invites aren't set up yet: ask your provider."],
    ["too_many_invites", "Too many invites for now. Try again later."],
    ["person_not_found", "That person is no longer on this machine."],
    ["machine_suspended", "Your provider has suspended this machine."],
    ["machine_unavailable", "This machine can't be reached right now."],
    ["unheard_of", "The request failed. Try again later."],
  ])("words the refusal %s in our own sentence", async (code, sentence) => {
    stubApi({ [URL]: people() }, { [`POST ${URL}`]: refusal(code) });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PeopleTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Invite someone" }),
    );
    await user.type(screen.getByLabelText("Email address"), "bob@example.com");
    await user.click(screen.getByRole("checkbox", { name: "Start" }));
    await user.click(screen.getByRole("button", { name: "Send invite" }));
    await vi.waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(sentence);
    });
    // The dialog stays for another try.
    expect(
      screen.getByRole("button", { name: "Send invite" }),
    ).toBeInTheDocument();
  });

  it("keeps its row actions reachable at a phone's width", async () => {
    mobile = true;
    stubApi({ [URL]: people() });
    renderWithProviders(<PeopleTab machine={machine} />);
    const edit = await screen.findByRole("button", { name: "Edit" });
    expect(edit.parentElement).toHaveClass("w-full", "flex-wrap");
  });

  it("counts members against the limit, not the owner", async () => {
    stubApi({ [URL]: people() });
    renderWithProviders(<PeopleTab machine={machine} />);
    expect(await screen.findByText("1 of 20")).toBeInTheDocument();
  });

  it("invites a view-only member with no permission boxes ticked", async () => {
    stubApi(
      { [URL]: people() },
      { [`POST ${URL}`]: { person: member(), mail: "sent" } },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PeopleTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Invite someone" }),
    );
    await user.type(screen.getByLabelText("Email address"), "bob@example.com");
    await user.click(screen.getByRole("button", { name: "Send invite" }));
    expect(bodiesOf("POST", URL)).toEqual([
      { email: "bob@example.com", permissions: [] },
    ]);
  });

  it("hides the empty Settings group for a container", async () => {
    stubApi({ [URL]: people() });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(
      <PeopleTab machine={{ ...machine, kind: "container" }} />,
    );
    await user.click(
      await screen.findByRole("button", { name: "Invite someone" }),
    );
    expect(screen.getByText("Activity", { selector: "p" })).toBeInTheDocument();
    expect(screen.queryByText("Settings", { selector: "p" })).toBeNull();
  });

  it("reads the list afresh when the tab comes back", async () => {
    const stub = stubApi({ [URL]: people() });
    const client = createAppQueryClient();
    const first = renderWithProviders(<PeopleTab machine={machine} />, {
      client,
    });
    await screen.findByText("owner@example.com");
    first.unmount();
    renderWithProviders(<PeopleTab machine={machine} />, { client });
    await vi.waitFor(() => {
      expect(stub.sent.filter((r) => r === `GET ${URL}`)).toHaveLength(2);
    });
  });

  it("keeps Remove (and only Remove) enabled on a suspended machine", async () => {
    stubApi({ [URL]: people([member({ status: "invited" })]) });
    renderWithProviders(
      <PeopleTab machine={{ ...machine, suspended: true }} />,
    );
    expect(await screen.findByRole("button", { name: "Remove" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Edit" })).toBeDisabled();
    expect(
      screen.getByRole("button", { name: "Resend invite" }),
    ).toBeDisabled();
  });
});
