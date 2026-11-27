import { afterEach, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { stubApi } from "@/test/fetch-stub";
import { formatExactDate, formatTime } from "@/lib/format";
import { ScheduleSimulatorDialog } from "./ScheduleSimulatorDialog";

afterEach(() => {
  vi.unstubAllGlobals();
});

// A job row's simulator asks Proxmox for the job's schedule with the iterations
// typed, and lists each time as Proxmox's window does: its date, then its time.
it("simulates a job's schedule and lists the times it fires", async () => {
  grantPermissions("view:cluster");
  // Mon 30 Nov and Tue 1 Dec 2026, 02:30 UTC.
  const first = 1796005800;
  const times = [first, first + 86400];
  const url =
    "/api/v1/clusters/c1/jobs/schedule-analyze?schedule=mon..fri+02%3A30&iterations=2";
  const api = stubApi({
    [url]: {
      items: [
        { timestamp: first, utc: "Mon Nov 30 02:30:00 2026" },
        { timestamp: first + 86400, utc: "Tue Dec  1 02:30:00 2026" },
      ],
      total: 2,
    },
  });
  const user = setupUser();
  renderWithProviders(
    <ScheduleSimulatorDialog
      clusterId="c1"
      schedule="mon..fri 02:30"
      variant="icon"
    />,
  );

  await user.click(screen.getByRole("button", { name: "Simulate schedule" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText("No simulation done")).toBeInTheDocument();
  await user.clear(within(dialog).getByLabelText("Iterations"));
  await user.type(within(dialog).getByLabelText("Iterations"), "2");
  await user.click(within(dialog).getByRole("button", { name: "Simulate" }));

  for (const ts of times) {
    expect(
      await within(dialog).findByText(formatExactDate(ts * 1000)),
    ).toBeInTheDocument();
  }
  expect(within(dialog).getAllByText(formatTime(first * 1000))).toHaveLength(2);
  expect(api.sent).toEqual([`GET ${url}`]);
});
