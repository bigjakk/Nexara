import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { bodiesOf, stubApi } from "@/test/fetch-stub";
import { formatDateTime } from "@/lib/format";
import type { PortalBackup } from "@/types/api";
import {
  ALL_PERMISSIONS,
  backup,
  backups,
  detail,
  restore,
} from "../portal.fixtures";
import { portalKeys } from "../api/portal-queries";
import { BackupsTab } from "./BackupsTab";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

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
      backups(
        [
          backup(),
          backup({ id: "b2", status: "deleting" as PortalBackup["status"] }),
        ],
        { checking_count: 2 },
      ),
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
