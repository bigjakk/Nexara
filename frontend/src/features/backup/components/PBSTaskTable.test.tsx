import { afterEach, describe, it, expect, vi, beforeEach } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { stubObjectUrls } from "@/test/object-url";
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
  vi.mocked(apiClient.get).mockReset();
  vi.mocked(apiClient.list).mockResolvedValue([]);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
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

// A running task's log is followed as PBS's task viewer follows it: once the log
// answers that the worker is gone (test_status's active), it is read again, now
// with how the task ended.
it("reads a running task's log again once the task ends", async () => {
  const user = userEvent.setup();
  const running: PBSTask = {
    upid: "UPID:pbs:00000002::verify::",
    node: "pbs",
    pid: 2,
    starttime: 1_780_000_000,
    worker_type: "verify",
    user: "root@pam",
  };
  vi.mocked(apiClient.page).mockImplementation((path) =>
    Promise.resolve(
      String(path).includes("/log")
        ? {
            items: [{ n: 1, t: "TASK OK" }],
            total: 1,
            // the first read already finds the worker gone: no timer to wait on
            active: false,
          }
        : { items: [running], total: 1 },
    ),
  );
  vi.mocked(apiClient.get).mockResolvedValue({
    upid: running.upid,
    status: "stopped",
    exitstatus: "OK",
    type: "verify",
    starttime: 1_780_000_000,
    endtime: 1_780_000_060,
  });
  render();
  await user.click(await screen.findByText("root@pam"));

  await waitFor(() => {
    expect(
      vi
        .mocked(apiClient.page)
        .mock.calls.filter(([path]) => String(path).includes("/log")).length,
    ).toBeGreaterThanOrEqual(2);
  });
});

// Download is PBS's task viewer's, offered once the task has stopped: the log's
// pages joined (PBS counts lines from 1), under PBS's file name for the UPID,
// task-<node>-<type>-<start in UTC>.log (src/api2/node/tasks.rs).
it("downloads a stopped task's whole log page by page under PBS's name", async () => {
  const { blobs } = stubObjectUrls();
  const click = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(() => undefined);
  const user = userEvent.setup();
  const upid =
    "UPID:pbs01:0000A1B2:00C0FFEE:00000001:66F1A2B3:verify:datastore01:nexara@pbs!token01:";
  const lines = (from: number, count: number) =>
    Array.from({ length: count }, (_, i) => ({
      n: from + i,
      t: `line ${String(from + i)}`,
    }));
  vi.mocked(apiClient.page).mockImplementation((path) => {
    const p = String(path);
    if (p.endsWith("/log?start=1&limit=5000")) {
      return Promise.resolve({ items: lines(1, 5000), total: 5002 });
    }
    if (p.endsWith("/log?start=5001&limit=5000")) {
      return Promise.resolve({ items: lines(5001, 2), total: 5002 });
    }
    return Promise.resolve(
      p.includes("/log")
        ? { items: lines(3, 5000), total: 5002 }
        : { items: [{ ...tasks(1)[0], upid } as PBSTask], total: 1 },
    );
  });
  render();
  await user.click(await screen.findByText("root@pam"));
  await user.click(await screen.findByRole("button", { name: "Download" }));

  await waitFor(() => {
    expect(blobs).toHaveLength(1);
  });
  expect((click.mock.contexts[0] as HTMLAnchorElement).download).toBe(
    "task-pbs01-verify-2024-09-23T17:17:39Z.log",
  );
  const text = (await blobs[0]?.text()) ?? "";
  expect(text.split("\n").slice(0, -1)).toHaveLength(5002);
  expect(text.endsWith("line 5001\nline 5002\n")).toBe(true);
});
