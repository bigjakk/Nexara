import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { formatDateTime } from "@/lib/format";
import { restore } from "../portal.fixtures";
import { RestoreBanner } from "./RestoreBanner";

const when = formatDateTime("2026-12-15T02:00:00Z");
const old = new Date(Date.now() - 25 * 3600_000).toISOString();

describe("RestoreBanner", () => {
  it.each([
    [
      "open",
      restore({ state: "finalizing" }),
      `Restoring the backup from ${when}…`,
    ],
    [
      "restored",
      restore({ state: "done", outcome: "restored" }),
      `The backup from ${when} was restored. Start the machine when you're ready.`,
    ],
    [
      "restored, held",
      restore({
        state: "done",
        outcome: "restored",
        attention: true,
        started_at: old,
      }),
      `The backup from ${when} was restored. Your provider will look at the machine before you can start it.`,
    ],
    [
      "empty, held",
      restore({ state: "failed", outcome: "failed_empty", attention: true }),
      "The restore failed and the machine has no disks now. Your provider has been told and will look at the machine.",
    ],
    [
      "unchanged",
      restore({ state: "failed", outcome: "failed_unchanged" }),
      "The restore failed. Nothing on the machine changed.",
    ],
    [
      "empty",
      restore({ state: "failed", outcome: "failed_empty" }),
      "The restore failed and the machine has no disks now. Try again or pick another backup. Your provider has been told.",
    ],
    [
      "locked",
      restore({
        state: "failed",
        outcome: "failed_locked",
        attention: true,
      }),
      "The restore did not finish. Your provider has been told and will look at the machine.",
    ],
    [
      "gone",
      restore({
        state: "failed",
        outcome: "failed_gone",
        attention: true,
        started_at: old,
      }),
      "The restore failed and the machine is gone for now. Your provider has been told and will look at the machine.",
    ],
    [
      "finalize",
      restore({
        state: "failed",
        outcome: "finalize_failed",
        attention: true,
      }),
      "The restore did not finish. Your provider has been told and will look at the machine.",
    ],
    [
      "not told, empty",
      restore({
        state: "failed",
        outcome: "failed_empty",
        provider_told: false,
      }),
      "The restore failed and the machine has no disks now. Try again or pick another backup. Contact your provider.",
    ],
    [
      "not told, gone",
      restore({
        state: "failed",
        outcome: "failed_gone",
        attention: true,
        provider_told: false,
      }),
      "The restore failed and the machine is gone for now. Contact your provider.",
    ],
    [
      "not told, restored and held",
      restore({
        state: "done",
        outcome: "restored",
        attention: true,
        provider_told: false,
      }),
      `The backup from ${when} was restored. You can't start it until your provider has looked at it. Contact your provider.`,
    ],
  ])("says the %s sentence", (_n, r, text) => {
    renderWithProviders(<RestoreBanner restore={r} />);
    expect(screen.getByText(text)).toBeInTheDocument();
  });

  it.each([
    ["none", null],
    [
      "an ended one older than a day",
      restore({ state: "done", outcome: "restored", started_at: old }),
    ],
    [
      "a resolved failure",
      restore({ state: "failed", outcome: "failed_locked", attention: false }),
    ],
  ])("shows nothing for %s", (_n, r) => {
    const { container } = renderWithProviders(<RestoreBanner restore={r} />);
    expect(container).toBeEmptyDOMElement();
  });
});
