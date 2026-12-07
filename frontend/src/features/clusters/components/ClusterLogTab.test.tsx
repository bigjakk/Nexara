import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { ClusterLogTab } from "./ClusterLogTab";

afterEach(() => {
  vi.unstubAllGlobals();
});

// Newest first whatever order Proxmox lists them in, and a line at error
// priority is marked.
it("lists the newest line first and marks an error", async () => {
  stubApi({
    "/api/v1/clusters/c1/log?max=500": {
      items: [
        {
          uid: 1,
          time: 1700000000,
          pri: 6,
          tag: "pmxcfs",
          pid: 10,
          node: "pve-01",
          user: "root@pam",
          msg: "older line",
        },
        {
          uid: 2,
          time: 1700000100,
          pri: 3,
          tag: "pvedaemon",
          pid: 11,
          node: "pve-02",
          user: "alice@pve",
          msg: "newer failure",
        },
      ],
      total: 2,
    },
  });
  renderWithProviders(<ClusterLogTab clusterId="c1" />);
  await screen.findByText("newer failure");
  const rows = screen.getAllByRole("row").slice(1);
  expect(rows[0]).toHaveTextContent("newer failure");
  expect(rows[0]).toHaveAttribute("data-severity", "error");
  expect(rows[1]).toHaveTextContent("older line");
  expect(rows[1]).not.toHaveAttribute("data-severity");
});
