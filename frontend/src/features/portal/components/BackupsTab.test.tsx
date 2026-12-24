import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { formatDateTime } from "@/lib/format";
import {
  ALL_PERMISSIONS,
  backup,
  backups,
  detail,
  ownBackups,
  restore,
} from "../portal.fixtures";
import { portalKeys } from "../api/portal-queries";
import { BackupsTab } from "./BackupsTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());
// Two hours east of UTC, whatever the machine running the test is on.
vi.mock("../lib/backup-schedule", async (orig) => ({
  ...(await orig<typeof import("../lib/backup-schedule")>()),
  browserOffsetMinutes: () => 120,
}));

const M = "/api/v1/portal/machines/m1";
const LIST = `${M}/backups`;
const CHECK = `${LIST}/b1/check`;
const RESTORE = `${LIST}/b1/restore`;
const machine = detail({ permissions: ALL_PERMISSIONS, state: "stopped" });
const when = formatDateTime("2026-12-15T02:00:00Z");

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const refusal =
  (error: string, status = 409) =>
  () =>
    json({ error, message: "node pve-01 said no" }, status);
const dialog = () => screen.getByRole("alertdialog");
const inDialog = (name: string) =>
  within(dialog()).getByRole("button", { name });

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("BackupsTab list", () => {
  it.each([
    [
      "rows, an unavailable one, a checking note and restores left",
      backups([backup(), backup({ id: "b2", status: "unavailable" })], {
        checking_count: 2,
      }),
      ["2 backups are being checked.", "2 restores left today", "Unavailable"],
      1,
    ],
    ["empty", backups([]), ["No backups yet"], 0],
    [
      "ask_provider",
      { ...backups([]), unavailable: "ask_provider" as const },
      ["Ask your provider about this machine's backups."],
      0,
    ],
    [
      "no restores left",
      backups([backup()], { restores_left_today: 0 }),
      ["No restores left today"],
      1,
    ],
  ])("shows %s", async (_n, data, texts, buttons) => {
    stubApi({ [LIST]: data });
    renderWithProviders(<BackupsTab machine={machine} />);
    for (const text of texts) {
      expect(await screen.findByText(text)).toBeInTheDocument();
    }
    expect(screen.queryAllByRole("button", { name: "Restore" })).toHaveLength(
      buttons,
    );
  });

  it.each([
    [
      "no restores left",
      backups([backup()], { restores_left_today: 0 }),
      machine,
    ],
    ["a restore open", backups([backup()], { restore: restore() }), machine],
    [
      "staff holding the machine",
      backups(),
      {
        ...machine,
        restore: restore({
          state: "done",
          outcome: "restored",
          attention: true,
        }),
      },
    ],
    ["the machine suspended", backups(), { ...machine, suspended: true }],
  ])("disables Restore with %s", async (_n, data, m) => {
    stubApi({ [LIST]: data });
    renderWithProviders(<BackupsTab machine={m} />);
    expect(
      await screen.findByRole("button", { name: "Restore" }),
    ).toBeDisabled();
  });
});

describe("RestoreDialog", () => {
  const open = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(await screen.findByRole("button", { name: "Restore" }));
  };

  it("checks, says what is lost, and restores once the name is typed", async () => {
    stubApi(
      { [LIST]: backups() },
      {
        [`POST ${CHECK}`]: { ok: true, snapshots: 2 },
        [`POST ${RESTORE}`]: { restore: { id: "r1", state: "dispatching" } },
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await open(user);

    expect(
      await screen.findByText(/and its 2 snapshots are deleted/),
    ).toBeInTheDocument();
    expect(dialog()).toHaveTextContent(`Restore the backup from ${when}?`);
    const confirm = inDialog("Restore");
    expect(confirm).toBeDisabled();
    await user.type(screen.getByRole("textbox"), "linux01");
    await user.click(confirm);

    await waitFor(() => {
      expect(bodiesOf("POST", RESTORE)).toEqual([{ confirm_name: "linux01" }]);
    });
    expect(toast.success).toHaveBeenCalledWith("Restore started");
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).toBeNull();
    });
  });

  it.each([
    ["a named machine", "linux01", "linux01"],
    ["a nameless machine", "  ", "restore"],
  ])("takes the typed word for %s", async (_n, name, word) => {
    stubApi(
      { [LIST]: backups() },
      {
        [`POST ${CHECK}`]: { ok: true, snapshots: 0 },
        [`POST ${RESTORE}`]: { restore: { id: "r1", state: "running" } },
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={{ ...machine, name }} />);
    await open(user);
    await screen.findByRole("textbox");
    expect(inDialog("Restore")).toBeDisabled();
    expect(dialog()).toHaveTextContent(`Type ${word} to confirm`);
    await user.type(screen.getByRole("textbox"), word);
    await user.click(inDialog("Restore"));
    await waitFor(() => {
      expect(bodiesOf("POST", RESTORE)).toEqual([{ confirm_name: word }]);
    });
  });

  it("shows a refusal in our sentence, inline, with no server text", async () => {
    stubApi(
      { [LIST]: backups() },
      {
        [`POST ${CHECK}`]: { ok: true, snapshots: 0 },
        [`POST ${RESTORE}`]: refusal("too_many_restores", 429),
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await open(user);
    await user.type(await screen.findByRole("textbox"), "linux01");
    await user.click(inDialog("Restore"));

    expect(
      await within(dialog()).findByText(
        "You've used today's restores. Try again tomorrow.",
      ),
    ).toBeInTheDocument();
    expect(dialog()).not.toHaveTextContent("pve-01");
    expect(toast.error).not.toHaveBeenCalled();
  });

  it("shuts a running machine down after a confirmation, then checks again by itself", async () => {
    let state = "running";
    const stub = stubApi(
      {
        [LIST]: backups(),
        [M]: () => json(detail({ state })),
      },
      {
        [`POST ${CHECK}`]: () =>
          state === "running"
            ? refusal("machine_running")()
            : json({ ok: true, snapshots: 0 }),
        [`POST ${M}/power/stop`]: () => {
          state = "stopped";
          return new Response(null, { status: 204 });
        },
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(
      <BackupsTab machine={{ ...machine, state: "running" }} />,
    );
    await open(user);
    expect(
      await within(dialog()).findByText("Shut the machine down first."),
    ).toBeInTheDocument();

    await user.click(inDialog("Shut down"));
    expect(stub.writes()).toEqual([`POST ${CHECK}`]);
    expect(
      within(dialog()).getByText("Shut the machine down?"),
    ).toBeInTheDocument();
    await user.click(inDialog("Shut down"));

    expect(bodiesOf("POST", `${M}/power/stop`)).toEqual([{ force: false }]);
    expect(
      await within(dialog()).findByText(/is lost\./, undefined, {
        timeout: 6000,
      }),
    ).toBeInTheDocument();
    expect(stub.writes().filter((r) => r === `POST ${CHECK}`)).toHaveLength(2);
  }, 15_000);

  it("checks again by itself once the machine stopped some other way", async () => {
    let state = "running";
    const stub = stubApi(
      {
        [LIST]: backups(),
        [M]: () => json(detail({ state })),
      },
      {
        [`POST ${CHECK}`]: () => {
          if (state === "running") {
            state = "stopped";
            return refusal("machine_running")();
          }
          return json({ ok: true, snapshots: 0 });
        },
      },
    );
    const user = userEvent.setup({ delay: null });
    const { queryClient } = renderWithProviders(
      <BackupsTab
        machine={{
          ...machine,
          state: "running",
          permissions: ["backup.read", "backup.restore"],
        }}
      />,
    );
    await open(user);
    expect(
      await within(dialog()).findByText("Shut the machine down first."),
    ).toBeInTheDocument();
    expect(
      within(dialog()).getByRole("button", { name: "Check again" }),
    ).toBeInTheDocument();
    // The machine read the dialog holds sees it stopped.
    await queryClient.invalidateQueries({ queryKey: portalKeys.machine("m1") });
    expect(await within(dialog()).findByText(/is lost\./)).toBeInTheDocument();
    expect(stub.writes().filter((r) => r === `POST ${CHECK}`)).toHaveLength(2);
  });

  it("goes back to the refusal when the machine was started after the check", async () => {
    stubApi(
      { [LIST]: backups() },
      {
        [`POST ${CHECK}`]: { ok: true, snapshots: 0 },
        [`POST ${RESTORE}`]: refusal("machine_running"),
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await open(user);
    await user.type(await screen.findByRole("textbox"), "linux01");
    await user.click(inDialog("Restore"));
    expect(
      await within(dialog()).findByText("Shut the machine down first."),
    ).toBeInTheDocument();
    expect(
      within(dialog()).getByRole("button", { name: "Check again" }),
    ).toBeInTheDocument();
  });

  it("offers no Shut down without control.stop", async () => {
    stubApi(
      { [LIST]: backups() },
      { [`POST ${CHECK}`]: refusal("machine_running") },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(
      <BackupsTab
        machine={{
          ...machine,
          state: "running",
          permissions: ["backup.read", "backup.restore"],
        }}
      />,
    );
    await open(user);
    expect(
      await within(dialog()).findByText("Shut the machine down first."),
    ).toBeInTheDocument();
    expect(
      within(dialog()).queryByRole("button", { name: "Shut down" }),
    ).toBeNull();
  });
});

describe("customer-made backups", () => {
  const SCHEDULE = `${M}/backup-schedule`;
  const saved = {
    schedule: "off",
    weekday: 0,
    hour: 0,
    minute: 7,
    next_at: null,
  };
  const dialogText = () => within(dialog());
  const on = { ...saved, schedule: "daily", next_at: "2026-12-19T02:07:00Z" };

  it.each([
    [
      "a scheduled one, with the next run",
      true,
      on,
      /^The scheduled backup on .+ failed\. The next one runs .+\.$/,
      true,
    ],
    [
      "a scheduled one, the schedule off",
      true,
      saved,
      /^The scheduled backup on .+ failed\.$/,
      true,
    ],
    [
      "one made by hand",
      false,
      on,
      /^The backup on .+ failed\. Try again, or contact your provider\.$/,
      true,
    ],
    [
      "backups no longer to be had here",
      false,
      on,
      /^The backup on .+ failed\.$/,
      false,
    ],
    [
      "held by staff, so no next run either",
      true,
      on,
      /^The scheduled backup on .+ failed\.$/,
      true,
      true,
    ],
    [
      "one made by hand, to someone who may not back up",
      false,
      on,
      /^The backup on .+ failed\.$/,
      true,
      false,
      ["backup.read"],
    ],
  ])(
    "says that the last backup failed: %s",
    async (
      _n,
      scheduled,
      plan,
      text,
      available,
      held = false,
      permissions = ALL_PERMISSIONS,
    ) => {
      stubApi({
        [LIST]: backups([], {
          own_backups: ownBackups({
            held,
            available,
            last_failure: { at: "2026-12-18T02:00:00Z", scheduled },
          }),
        }),
        [SCHEDULE]: plan,
      });
      renderWithProviders(
        <BackupsTab machine={{ ...machine, permissions: [...permissions] }} />,
      );
      // The next run would show only once the schedule is read.
      if (held) await screen.findByText(/^Next/);
      expect(await screen.findByText(text)).toBeInTheDocument();
    },
  );

  it("does not say staff were told when no notice went out", async () => {
    stubApi({
      [LIST]: backups([], { own_backups: ownBackups({ held: true }) }),
      [SCHEDULE]: saved,
    });
    const untold = restore({
      state: "done",
      outcome: "restored",
      attention: true,
      provider_told: false,
    });
    renderWithProviders(
      <BackupsTab machine={{ ...machine, restore: untold }} />,
    );
    expect(
      await screen.findByText(
        /^Restores and backups wait until your provider has looked/,
      ),
    ).toBeInTheDocument();
  });

  it("backs up now after a confirmation that says the oldest is replaced at the limit", async () => {
    const stub = stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups({ count: 3 }) }),
        [SCHEDULE]: saved,
      },
      { [`POST ${LIST}`]: { backup: { id: "b9", state: "running" } } },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    expect(
      await screen.findByText("3 of 3 backups made here"),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Back up now" }));
    expect(dialog()).toHaveTextContent("the oldest one is replaced");
    expect(stub.writes()).toEqual([]);
    await user.click(inDialog("Back up"));
    await waitFor(() => {
      expect(stub.writes()).toEqual([`POST ${LIST}`]);
    });
    expect(toast.success).toHaveBeenCalledWith("Backup started");
  });

  it.each([
    ["running", "The machine keeps running while it is backed up."],
    ["stopped", "The machine is stopped, so it is backed up as it is."],
  ])(
    "says nothing of replacing below the limit, for one that is %s",
    async (state, text) => {
      stubApi({
        [LIST]: backups([], { own_backups: ownBackups({ count: 1 }) }),
        [SCHEDULE]: saved,
      });
      const user = userEvent.setup({ delay: null });
      renderWithProviders(<BackupsTab machine={{ ...machine, state }} />);
      await user.click(
        await screen.findByRole("button", { name: "Back up now" }),
      );
      expect(dialogText().getByText(text)).toBeInTheDocument();
    },
  );

  it("asks again, in the same dialog, before a backup during which the machine must stay stopped", async () => {
    const answers = [
      refusal("stopped_backup"),
      () => json({ backup: { id: "b9", state: "running" } }, 202),
    ];
    stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups() }),
        [SCHEDULE]: saved,
      },
      { [`POST ${LIST}`]: () => (answers.shift() ?? refusal("other"))() },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Back up now" }),
    );
    await user.click(inDialog("Back up"));
    expect(await dialogText().findByRole("alert")).toHaveTextContent(
      "This machine is backed up while it is stopped. If you start it before its backup has run, it is shut down until the backup is done.",
    );
    expect(toast.error).not.toHaveBeenCalled();
    await user.click(inDialog("Back up"));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).toBeNull();
    });
    expect(bodiesOf("POST", LIST)).toEqual([
      { accept_stopped: false },
      { accept_stopped: true },
    ]);
  });

  it("tells a customer who closed the dialog too soon that no backup was started", async () => {
    let answer: (r: Response) => void = () => undefined;
    stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups() }),
        [SCHEDULE]: saved,
      },
      {
        [`POST ${LIST}`]: () =>
          new Promise<Response>((resolve) => {
            answer = resolve;
          }),
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Back up now" }),
    );
    await user.click(inDialog("Back up"));
    expect(inDialog("Back up")).toBeDisabled();
    await user.click(inDialog("Cancel"));
    answer(refusal("stopped_backup")());
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "The backup wasn't started. Choose Back up now again to confirm it.",
      );
    });
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it.each([
    [
      "one is running",
      ownBackups({
        running: { started_at: "2026-12-15T03:00:00Z", scheduled: false },
      }),
      `Backing up since ${formatDateTime("2026-12-15T03:00:00Z")}`,
    ],
    [
      "none are left today",
      ownBackups({ left_today: 0 }),
      "No backups left today",
    ],
  ])(
    "disables Back up now, with the reason, when %s",
    async (_n, own, reason) => {
      stubApi({
        [LIST]: backups([], { own_backups: own }),
        [SCHEDULE]: saved,
      });
      renderWithProviders(<BackupsTab machine={machine} />);
      expect(
        await screen.findByRole("button", { name: "Back up now" }),
      ).toBeDisabled();
      expect(screen.getByText(new RegExp(reason))).toBeInTheDocument();
    },
  );

  it("offers no Back up now and no editable schedule without backup.create, or when none are offered", async () => {
    stubApi({
      [LIST]: backups([], { own_backups: ownBackups() }),
      [SCHEDULE]: saved,
    });
    const { unmount } = renderWithProviders(
      <BackupsTab machine={{ ...machine, permissions: ["backup.read"] }} />,
    );
    expect(await screen.findByLabelText("Repeat")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Save schedule" })).toBeNull();
    unmount();

    stubApi({
      [LIST]: backups([], { own_backups: ownBackups({ available: false }) }),
    });
    renderWithProviders(<BackupsTab machine={machine} />);
    await screen.findByText("No backups yet");
    expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
    expect(screen.queryByText("Schedule")).toBeNull();
  });

  // A schedule left on when backups stopped being offered (the guest moved off the target's node)
  // keeps its off switch, and only that.
  it("lets a schedule left on be turned off while backups are not offered", async () => {
    stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups({ available: false }) }),
        [SCHEDULE]: { ...saved, schedule: "daily", hour: 3 },
      },
      { [`PUT ${SCHEDULE}`]: saved },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    const repeat = await screen.findByLabelText("Repeat");
    expect(
      within(repeat)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Off", "Daily"]);
    await user.selectOptions(repeat, "off");
    await user.click(screen.getByRole("button", { name: "Save schedule" }));
    await waitFor(() => {
      expect(bodiesOf("PUT", SCHEDULE)).toEqual([
        { schedule: "off", weekday: 0, hour: 0 },
      ]);
    });
  });

  // Staff turned Make backups off with a schedule on: it does not run, so no next run is promised.
  it("shows no schedule that does not run to someone who can't turn it off", async () => {
    stubApi({
      [LIST]: backups([], { own_backups: ownBackups({ available: false }) }),
      [SCHEDULE]: { ...saved, schedule: "daily", hour: 3 },
    });
    const { queryClient } = renderWithProviders(
      <BackupsTab
        machine={{
          ...machine,
          permissions: ALL_PERMISSIONS.filter((p) => p !== "backup.create"),
        }}
      />,
    );
    await waitFor(() => {
      expect(
        queryClient.getQueriesData({}).map(([, data]) => data),
      ).toContainEqual(expect.objectContaining({ schedule: "daily" }));
    });
    expect(screen.queryByText("Schedule")).toBeNull();
  });

  // Delete waits too, so its reason comes first and reaches a member who may only delete.
  it.each<[string, string[], number]>([
    ["every permission", ALL_PERMISSIONS, 3],
    ["every permission and none left today", ALL_PERMISSIONS, 0],
    ["only backup.delete", ["backup.read", "backup.delete"], 3],
  ])(
    "holds Back up now and Delete on the server's raw hold, in its own words, with %s",
    async (_n, permissions, left) => {
      stubApi({
        [LIST]: backups([backup({ origin: "you" })], {
          own_backups: ownBackups({ held: true, left_today: left }),
        }),
        [SCHEDULE]: saved,
      });
      // A retryable failed restore: still held, and the provider was told of it.
      const ended = restore({ state: "failed", outcome: "failed_empty" });
      renderWithProviders(
        <BackupsTab machine={{ ...machine, permissions, restore: ended }} />,
      );
      expect(
        await screen.findByRole("button", { name: "Delete" }),
      ).toBeDisabled();
      const make = screen.queryByRole("button", { name: "Back up now" });
      if (permissions.includes("backup.create")) {
        expect(make).toBeDisabled();
      } else {
        expect(make).toBeNull();
      }
      expect(
        screen.getByText(
          /Your provider is looking at this machine\. Try again later\./,
        ),
      ).toBeInTheDocument();
    },
  );

  it("words needs_provider as the backups' hold, and keeps Save off on a suspended machine", async () => {
    stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups() }),
        [SCHEDULE]: saved,
      },
      { [`POST ${LIST}`]: refusal("needs_provider") },
    );
    const user = userEvent.setup({ delay: null });
    const { unmount } = renderWithProviders(<BackupsTab machine={machine} />);
    await user.click(
      await screen.findByRole("button", { name: "Back up now" }),
    );
    await user.click(inDialog("Back up"));
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "This machine is waiting for your provider. Try again later.",
      );
    });
    unmount();

    stubApi({
      [LIST]: backups([], { own_backups: ownBackups() }),
      [SCHEDULE]: saved,
    });
    renderWithProviders(
      <BackupsTab machine={{ ...machine, suspended: true }} />,
    );
    await user.selectOptions(await screen.findByLabelText("Repeat"), "daily");
    expect(
      screen.getByRole("button", { name: "Save schedule" }),
    ).toBeDisabled();
  });

  it("deletes only a backup made in the portal, after a confirmation", async () => {
    const stub = stubApi({
      [LIST]: backups(
        [
          backup({ id: "b1", origin: "you" }),
          backup({ id: "b2", origin: "provider" }),
          backup({ id: "b3" }),
          backup({ id: "b4", origin: "schedule", status: "deleting" }),
        ],
        { own_backups: ownBackups({ count: 1 }) },
      ),
      [SCHEDULE]: saved,
    });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await screen.findByText("Made by you");
    expect(screen.getAllByText("Your provider's")).toHaveLength(2);
    expect(screen.getByText("Being deleted")).toBeInTheDocument();
    // The provider's two, the one without an origin and the deleting one have none.
    expect(screen.getAllByRole("button", { name: "Delete" })).toHaveLength(1);
    // A deleting backup can't be restored either.
    expect(screen.getAllByRole("button", { name: "Restore" })).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "Delete" }));
    expect(dialog()).toHaveTextContent("This can't be undone");
    expect(stub.writes()).toEqual([]);
    await user.click(inDialog("Delete backup"));
    await waitFor(() => {
      expect(stub.writes()).toEqual([`DELETE ${LIST}/b1`]);
    });
  });

  it("reads a refusal in the portal's words", async () => {
    stubApi(
      {
        [LIST]: backups([backup({ origin: "you" })], {
          own_backups: ownBackups(),
        }),
        [SCHEDULE]: saved,
      },
      { [`DELETE ${LIST}/b1`]: refusal("backup_protected") },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await user.click(inDialog("Delete backup"));
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "Your provider protected this backup.",
      );
    });
  });

  // A container on a storage without snapshots is backed up only while it is stopped.
  it("tells a container's owner why it can't be backed up as it runs", async () => {
    stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups() }),
        [SCHEDULE]: saved,
      },
      {
        [`POST ${LIST}`]: refusal("stop_first"),
        [`PUT ${SCHEDULE}`]: refusal("no_live_backups"),
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(
      <BackupsTab
        machine={{ ...machine, kind: "container", state: "running" }}
      />,
    );
    await user.click(
      await screen.findByRole("button", { name: "Back up now" }),
    );
    await user.click(inDialog("Back up"));
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "This machine can only be backed up while it is stopped. Stop it first, or ask your provider.",
      );
    });
    await user.selectOptions(await screen.findByLabelText("Repeat"), "daily");
    await user.click(screen.getByRole("button", { name: "Save schedule" }));
    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith(
        "This machine can't be backed up while it runs, so a schedule won't work. Ask your provider.",
      );
    });
  });

  it("sends the schedule in UTC, weekday and hour moved together", async () => {
    stubApi(
      {
        [LIST]: backups([], { own_backups: ownBackups() }),
        [SCHEDULE]: saved,
      },
      {
        [`PUT ${SCHEDULE}`]: {
          schedule: "weekly",
          weekday: 0,
          hour: 23,
          minute: 7,
          next_at: "2026-12-20T23:07:00Z",
        },
      },
    );
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<BackupsTab machine={machine} />);
    await user.selectOptions(await screen.findByLabelText("Repeat"), "weekly");
    await user.selectOptions(screen.getByLabelText("Day"), "1");
    // The options are UTC hours named by local time: 01:07 here is 23:07 UTC the day before.
    await user.selectOptions(screen.getByLabelText("Time"), "01:07");
    await user.click(screen.getByRole("button", { name: "Save schedule" }));
    // Local Monday 01:00 at UTC+2 is Sunday 23:00 UTC.
    await waitFor(() => {
      expect(bodiesOf("PUT", SCHEDULE)).toEqual([
        { schedule: "weekly", weekday: 0, hour: 23 },
      ]);
    });
    expect(
      await screen.findByText(
        `Next backup ${formatDateTime("2026-12-20T23:07:00Z")}`,
      ),
    ).toBeInTheDocument();
  });
});
