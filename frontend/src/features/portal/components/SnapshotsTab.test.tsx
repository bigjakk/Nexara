import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import {
  ALL_PERMISSIONS,
  detail,
  restore,
  snapshot,
  snapshots,
} from "../portal.fixtures";
import { SnapshotsTab } from "./SnapshotsTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const URL = "/api/v1/portal/machines/m1/snapshots";
const machine = detail({ permissions: ALL_PERMISSIONS });
const refusal =
  (error: string, status = 409) =>
  () =>
    new Response(JSON.stringify({ error, message: "node pve-01 said no" }), {
      status,
      headers: { "Content-Type": "application/json" },
    });

const inDialog = (name: string) =>
  within(screen.getByRole("alertdialog")).getByRole("button", { name });

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("SnapshotsTab", () => {
  it("lists snapshots with who took them and offers delete only where allowed", async () => {
    stubApi({
      [URL]: snapshots([
        snapshot(),
        snapshot({
          name: "portal-b",
          taken_by: "bob@example.com",
          can_delete: false,
        }),
        snapshot({
          name: "daily",
          source: "provider",
          taken_by: null,
          can_delete: false,
          memory: true,
        }),
        snapshot({ name: "portal-c", pending: true, created_at: null }),
      ]),
    });
    renderWithProviders(<SnapshotsTab machine={machine} />);

    expect(await screen.findByText("3 of 3 used")).toBeInTheDocument();
    expect(screen.getAllByText(/Taken by you$/)).toHaveLength(2);
    expect(screen.getByText(/Taken by bob@example.com/)).toBeInTheDocument();
    expect(screen.getByText(/Taken by your provider/)).toBeInTheDocument();
    expect(screen.getByText("Memory")).toBeInTheDocument();
    expect(screen.getByText("Taking…")).toBeInTheDocument();
    // Pending and not-deletable rows have no Delete; pending has no Roll back.
    expect(screen.getAllByRole("button", { name: "Delete" })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "Roll back" })).toHaveLength(
      3,
    );
  });

  it("shows the one sentence when the machine cannot snapshot", async () => {
    stubApi({ [URL]: snapshots([], { supported: false }) });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    expect(
      await screen.findByText("Snapshots aren't available for this machine."),
    ).toBeInTheDocument();
  });

  it.each([
    [false, "vm"],
    [true, "container"],
  ] as const)(
    "offers memory only on a VM that allows it (allowed %s on a %s)",
    async (allowed, kind) => {
      stubApi({ [URL]: snapshots([], { memory_allowed: allowed }) });
      const user = userEvent.setup({ delay: null });
      renderWithProviders(<SnapshotsTab machine={{ ...machine, kind }} />);
      await user.click(
        await screen.findByRole("button", { name: "Take snapshot" }),
      );
      expect(screen.queryByLabelText("Include memory")).toBeNull();
    },
  );

  it("takes a snapshot with the description and memory", async () => {
    stubApi(
      { [URL]: snapshots([], { memory_allowed: true }) },
      { [`POST ${URL}`]: { status: "requested", name: "portal-x" } },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Take snapshot" }),
    );
    await user.type(screen.getByLabelText(/Description/), "  before  ");
    await user.click(screen.getByLabelText("Include memory"));
    await user.click(
      screen.getByRole("button", { name: "Take snapshot", hidden: false }),
    );
    expect(bodiesOf("POST", URL)).toEqual([
      { description: "before", memory: true },
    ]);
  });

  it("rolls back only once the snapshot's name is typed", async () => {
    const stub = stubApi({ [URL]: snapshots() });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await user.click(await screen.findByRole("button", { name: "Roll back" }));

    const confirm = inDialog("Roll back");
    expect(confirm).toBeDisabled();
    await user.type(screen.getByRole("textbox"), "portal-2026121");
    expect(confirm).toBeDisabled();
    await user.type(screen.getByRole("textbox"), "6-0412");
    expect(confirm).toBeEnabled();
    await user.click(confirm);
    expect(stub.writes()).toEqual([
      `POST ${URL}/portal-20261216-0412/rollback`,
    ]);
  });

  it.each([
    ["staff hold the machine", true, true],
    ["no restore", false, false],
  ])("disables Roll back, not Delete, when %s", async (_n, attention, off) => {
    stubApi({ [URL]: snapshots() });
    renderWithProviders(
      <SnapshotsTab
        machine={{
          ...machine,
          restore: restore({ state: "done", outcome: "restored", attention }),
        }}
      />,
    );
    const rollback = await screen.findByRole("button", { name: "Roll back" });
    expect(rollback.hasAttribute("disabled")).toBe(off);
    expect(screen.getByRole("button", { name: "Delete" })).toBeEnabled();
  });

  it("deletes after a confirmation", async () => {
    const stub = stubApi({ [URL]: snapshots() });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    expect(stub.writes()).toEqual([]);
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Delete",
      }),
    );
    expect(stub.writes()).toEqual([`DELETE ${URL}/portal-20261216-0412`]);
  });

  it.each([
    ["snapshot_limit", "You've used all your snapshots. Delete one first."],
    [
      "not_newest",
      "Only the newest snapshot can be rolled back on this machine.",
    ],
    [
      "provider_snapshot",
      "Snapshots your provider took can't be deleted here.",
    ],
    [
      "previous_tenure",
      "Snapshots from before this machine was yours can't be rolled back or deleted here.",
    ],
    ["low_space", "There isn't enough free space for a snapshot."],
    ["machine_busy", "The machine is busy. Try again in a minute."],
    [
      "too_many_requests",
      "Too many snapshot requests for this machine. Try again in a minute.",
    ],
    ["unavailable", "Snapshots are unavailable right now."],
    [
      "config_changed",
      "This snapshot is from before your provider changed the machine's settings, so it can't be rolled back here.",
    ],
    ["unheard_of", "The request failed. Try again later."],
  ])("words the refusal %s in our own sentence", async (code, sentence) => {
    stubApi(
      { [URL]: snapshots() },
      { [`POST ${URL}/portal-20261216-0412/rollback`]: refusal(code) },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await user.click(await screen.findByRole("button", { name: "Roll back" }));
    await user.type(screen.getByRole("textbox"), "portal-20261216-0412");
    await user.click(inDialog("Roll back"));
    await vi.waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(sentence);
    });
  });

  it("reads the list again every 3 s while a snapshot is pending", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const stub = stubApi({ [URL]: snapshots([snapshot({ pending: true })]) });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await screen.findByText("Taking…");
    const reads = () => stub.sent.filter((r) => r === `GET ${URL}`).length;
    const before = reads();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3_100);
    });
    expect(reads()).toBeGreaterThan(before);
    vi.useRealTimers();
  });

  it("forgets the description and memory choice after Cancel", async () => {
    stubApi({ [URL]: snapshots([], { memory_allowed: true }) });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Take snapshot" }),
    );
    await user.type(screen.getByLabelText(/Description/), "draft");
    await user.click(screen.getByLabelText("Include memory"));
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await user.click(screen.getByRole("button", { name: "Take snapshot" }));
    expect(screen.getByLabelText(/Description/)).toHaveValue("");
    expect(screen.getByLabelText("Include memory")).not.toBeChecked();
  });

  it("offers Roll back only on a snapshot that can be rolled back", async () => {
    stubApi({
      [URL]: snapshots([
        snapshot({ name: "portal-a" }),
        snapshot({
          name: "old",
          source: "provider",
          taken_by: null,
          can_delete: false,
          can_rollback: false,
        }),
      ]),
    });
    renderWithProviders(<SnapshotsTab machine={machine} />);
    await screen.findByText("old");
    expect(screen.getAllByRole("button", { name: "Roll back" })).toHaveLength(
      1,
    );
  });
});
