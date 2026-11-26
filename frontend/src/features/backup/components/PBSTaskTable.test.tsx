import { describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { PBSTaskTable } from "./PBSTaskTable";
import type { PBSTask } from "../types/backup";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

function tasks(count: number): PBSTask[] {
  return Array.from({ length: count }, (_, i) => ({
    upid: `UPID:pbs:0000${String(i).padStart(4, "0")}::backup::`,
    node: "pbs",
    pid: 1000 + i,
    starttime: 1_780_000_000 + i,
    endtime: 1_780_000_060 + i,
    status: "OK",
    worker_type: "backup",
    user: "root@pam",
  }));
}

/** What PBS answers: total is the offset plus the rows, and one more while the page was full. */
function answer(items: PBSTask[], total: number) {
  vi.mocked(apiClient.page).mockResolvedValue({ items, total });
}

const lastRequest = () =>
  String(vi.mocked(apiClient.page).mock.calls.at(-1)?.[0]);
const render = () =>
  renderWithProviders(
    <PBSTaskTable
      pbsId="pbs-1"
      datastores={["datastore01", "datastore02"]}
      canManage
    />,
  );

beforeEach(() => {
  vi.mocked(apiClient.page).mockReset();
  vi.mocked(apiClient.list).mockResolvedValue([]);
});

it("asks PBS for the datastore and result picked, not the browser", async () => {
  answer(tasks(2), 2);
  const user = userEvent.setup();
  render();
  await screen.findAllByText("backup");

  await user.selectOptions(screen.getByLabelText("Datastore"), "datastore01");
  await user.selectOptions(screen.getByLabelText("Task result"), "error");

  const url = new URL(lastRequest(), "http://x");
  expect(url.searchParams.get("store")).toBe("datastore01");
  expect(url.searchParams.get("statusfilter")).toBe("error");
  expect(url.searchParams.get("limit")).toBe("50");
});

describe("paging on PBS's total", () => {
  it("steps by offset while PBS says more exist, and starts over on a filter", async () => {
    // A full page of 50 reads total 51: one more exists.
    answer(tasks(50), 51);
    const user = userEvent.setup();
    render();
    const next = await screen.findByRole("button", { name: "Next page" });

    // The second page is short, so PBS's total reaches no further.
    answer(tasks(5), 55);
    await user.click(next);
    await screen.findByText("Page 2");
    expect(new URL(lastRequest(), "http://x").searchParams.get("start")).toBe(
      "50",
    );
    expect(screen.getByRole("button", { name: "Next page" })).toBeDisabled();

    await user.selectOptions(screen.getByLabelText("Task type"), "verify");
    expect(new URL(lastRequest(), "http://x").searchParams.has("start")).toBe(
      false,
    );
  });
});

it("says why a list can be thin when PBS returns no tasks", async () => {
  answer([], 0);
  render();
  expect(
    await screen.findByText(/Sys\.Audit on \/system\/tasks/),
  ).toBeInTheDocument();
});

it("says when a long task log was cut to its last lines", async () => {
  const user = userEvent.setup();
  vi.mocked(apiClient.page).mockImplementation((path) =>
    Promise.resolve(
      String(path).includes("/log")
        ? {
            items: [
              { n: 1001, t: "TASK OK" },
              { n: 1002, t: "end" },
            ],
            total: 6000,
          }
        : { items: tasks(1), total: 1 },
    ),
  );
  render();
  await user.click(await screen.findByText("root@pam"));
  expect(
    await screen.findByText("Showing the last 2 of 6,000 lines."),
  ).toBeInTheDocument();
});

it("stops a running task through the PBS route once confirmed", async () => {
  const user = userEvent.setup();
  const running: PBSTask = {
    upid: "UPID:pbs:00000000::backup::",
    node: "pbs",
    pid: 1,
    starttime: 1_780_000_000,
    worker_type: "backup",
    user: "root@pam",
  };
  vi.mocked(apiClient.page).mockImplementation((path) =>
    Promise.resolve(
      String(path).includes("/log")
        ? { items: [], total: 0 }
        : { items: [running], total: 1 },
    ),
  );
  vi.mocked(apiClient.post).mockResolvedValue({ upid: "", status: "stopped" });
  render();
  await user.click(await screen.findByText("root@pam"));
  await user.click(await screen.findByRole("button", { name: "Stop" }));
  const dialog = screen.getByRole("alertdialog", { name: "Stop this task?" });
  expect(apiClient.post).not.toHaveBeenCalled();

  await user.click(within(dialog).getByRole("button", { name: "Stop" }));
  await waitFor(() => {
    expect(apiClient.post).toHaveBeenCalledWith(
      `/api/v1/pbs-servers/pbs-1/tasks/${encodeURIComponent(running.upid)}/stop`,
    );
  });
});
