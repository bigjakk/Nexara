import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { formatDateTime } from "@/lib/format";
import { stubApi } from "@/test/fetch-stub";
import type { PortalActivityEvent } from "@/types/api";
import { ActivityTab } from "./ActivityTab";

const URL = "/api/v1/portal/machines/m1/activity";
const ev = (over: Partial<PortalActivityEvent>): PortalActivityEvent => ({
  time: "2026-12-16T04:00:00Z",
  action: "power.start",
  outcome: "ok",
  actor: "you",
  actor_email: null,
  subject: null,
  ...over,
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("ActivityTab", () => {
  it.each([
    [{ actor: "you" }, "You"],
    [{ actor: "member", actor_email: "bob@example.com" }, "bob@example.com"],
    [{ actor: "provider" }, "Your provider"],
    [{ actor: "system", action: "state.stopped" }, "System"],
  ] as const)("names the actor of %j as %s", async (over, who) => {
    stubApi({ [URL]: { items: [ev(over)], next_before: null } });
    renderWithProviders(<ActivityTab machineId="m1" />);
    expect(
      await screen.findByText(new RegExp(`· ${who}$`)),
    ).toBeInTheDocument();
  });

  it("words the action and its subject, and the outcome", async () => {
    stubApi({
      [URL]: {
        items: [
          ev({
            action: "snapshot.create",
            subject: "portal-x",
            outcome: "running",
          }),
          ev({
            action: "person.add",
            subject: "bob@example.com",
            outcome: "failed",
          }),
        ],
        next_before: null,
      },
    });
    renderWithProviders(<ActivityTab machineId="m1" />);
    expect(await screen.findByText("Took a snapshot")).toBeInTheDocument();
    expect(screen.getByText("portal-x")).toBeInTheDocument();
    expect(screen.getByText("Invited")).toBeInTheDocument();
    expect(screen.getByText("Running")).toBeInTheDocument();
    expect(screen.getByText("Failed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
  });

  it("words a backup restore with its time, or without when staff did it", async () => {
    stubApi({
      [URL]: {
        items: [
          ev({ action: "backup.restore", subject: "2026-12-15T02:00:00Z" }),
          ev({ action: "backup.restore", subject: null, actor: "provider" }),
        ],
        next_before: null,
      },
    });
    renderWithProviders(<ActivityTab machineId="m1" />);
    expect(
      await screen.findByText(
        `Restored the backup from ${formatDateTime("2026-12-15T02:00:00Z")}`,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Restored a backup")).toBeInTheDocument();
  });

  it("words the backup events, and the system as Scheduled or Automatic", async () => {
    const at = "2026-12-15T02:00:00Z";
    stubApi({
      [URL]: {
        items: [
          ev({ action: "backup.create", actor: "system" }),
          ev({ action: "backup.create", actor: "you" }),
          ev({ action: "backup.delete", subject: at, actor: "system" }),
          ev({ action: "backup.skip", subject: at, actor: "system" }),
          ev({ action: "backup.restore", subject: at, actor: "system" }),
        ],
        next_before: null,
      },
    });
    renderWithProviders(<ActivityTab machineId="m1" />);
    const when = formatDateTime(at);
    expect(
      await screen.findByText(`Deleted the backup from ${when}`),
    ).toBeInTheDocument();
    expect(
      screen.getByText(`A scheduled backup due at ${when} was skipped`),
    ).toBeInTheDocument();
    expect(screen.getAllByText("Made a backup")).toHaveLength(2);
    expect(screen.getAllByText(/· Scheduled$/)).toHaveLength(2);
    expect(screen.getByText(/· Automatic$/)).toBeInTheDocument();
    expect(screen.getByText(/· You$/)).toBeInTheDocument();
    // Only the backups' own events are relabelled.
    expect(screen.getByText(/· System$/)).toBeInTheDocument();
  });

  it("loads more with next_before until there is none", async () => {
    const before = "2026-12-16T03:00:00Z";
    const stub = stubApi({
      [URL]: { items: [ev({})], next_before: before },
      [`${URL}?before=${encodeURIComponent(before)}`]: {
        items: [ev({ action: "console.open" })],
        next_before: null,
      },
    });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<ActivityTab machineId="m1" />);
    await user.click(await screen.findByRole("button", { name: "Load more" }));
    expect(await screen.findByText("Opened the console")).toBeInTheDocument();
    expect(screen.getByText("Started the machine")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
    expect(stub.sent).toContain(
      `GET ${URL}?before=${encodeURIComponent(before)}`,
    );
  });

  it("reads a member's leave as their address and no subject, and the provider with none", async () => {
    stubApi({
      [URL]: {
        items: [
          ev({
            action: "person.leave",
            actor: "member",
            actor_email: "bob@example.com",
          }),
          ev({ action: "power.stop", actor: "provider" }),
        ],
        next_before: null,
      },
    });
    renderWithProviders(<ActivityTab machineId="m1" />);
    expect(await screen.findByText("Left the machine")).toBeInTheDocument();
    expect(screen.getByText(/· bob@example.com$/)).toBeInTheDocument();
    expect(screen.getByText(/· Your provider$/)).toBeInTheDocument();
  });

  it("says so when loading more fails", async () => {
    const before = "2026-12-16T03:00:00Z";
    stubApi({
      [URL]: { items: [ev({})], next_before: before },
      [`${URL}?before=${encodeURIComponent(before)}`]: () =>
        new Response("{}", { status: 500 }),
    });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<ActivityTab machineId="m1" />);
    await user.click(await screen.findByRole("button", { name: "Load more" }));
    expect(await screen.findByText("Could not load more.")).toBeInTheDocument();
  });
});
