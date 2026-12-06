import { afterEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import { NodeTaskHistory } from "./NodeTaskHistory";

const BASE = "/api/v1/clusters/c1/nodes/pve-01/tasks";
const task = (i: number) => ({
  upid: `UPID:pve-01:0000000${String(i)}:00000001:6700000${String(i)}:qmstart:10${String(i)}:alice@pve:`,
  node: "pve-01",
  starttime: 1700000000 + i,
  endtime: 1700000002 + i,
  type: "qmstart",
  id: `10${String(i)}`,
  user: "alice@pve",
  status: "OK",
});

afterEach(() => {
  vi.unstubAllGlobals();
});

// The filters reach the node's task route, and the next page asks for its
// offset against Proxmox's total.
it("sends its filters and pages by offset", async () => {
  const first = `${BASE}?limit=50&start=0`;
  const filtered = `${BASE}?limit=50&start=0&typefilter=qmstart&statusfilter=error`;
  const next = `${BASE}?limit=50&start=50&typefilter=qmstart&statusfilter=error`;
  const api = stubApi({
    [first]: { items: [task(1)], total: 1 },
    [filtered]: { items: [task(2)], total: 120 },
    [next]: { items: [task(3)], total: 120 },
  });
  const user = setupUser();
  renderWithProviders(<NodeTaskHistory clusterId="c1" nodeName="pve-01" />);
  await screen.findByText("101");

  await user.type(screen.getByLabelText("Task type"), "qmstart{Enter}");
  await user.selectOptions(screen.getByLabelText("Task result"), "error");
  await screen.findByText("102");
  expect(screen.getByText("1-1 of 120")).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Next page" }));
  await waitFor(() => {
    expect(api.sent).toContain(`GET ${next}`);
  });
  await within(screen.getByRole("table")).findByText("103");
});

// An open running row is followed: when Proxmox says it stopped (a Stop included),
// the list is read again, so the row leaves Running and Stop goes.
it("reads the list again when an open running task has stopped", async () => {
  const running = { ...task(4), endtime: 0, status: "RUNNING" };
  const list = `${BASE}?limit=50&start=0&source=all`;
  const enc = encodeURIComponent(running.upid);
  const api = stubApi({
    [list]: { items: [running], total: 1 },
    [`/api/v1/clusters/c1/tasks/${enc}`]: {
      status: "stopped",
      exitstatus: "OK",
    },
    [`/api/v1/clusters/c1/tasks/${enc}/log`]: { items: [], total: 0 },
  });
  const user = setupUser();
  renderWithProviders(<NodeTaskHistory clusterId="c1" nodeName="pve-01" />);
  await user.click(await screen.findByLabelText("Running too"));
  await user.click(await screen.findByText("104"));
  await waitFor(() => {
    expect(api.sent.filter((r) => r === `GET ${list}`).length).toBeGreaterThan(
      1,
    );
  });
});
