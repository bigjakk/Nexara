import { afterEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { setupUser } from "@/test/user";
import type { HostRef } from "@/lib/host-ref";
import { AptHistoryView } from "./AptHistoryView";

const HOST: HostRef = { kind: "pve-node", clusterId: "c1", node: "pve-01" };
const HISTORY = "/api/v1/clusters/c1/nodes/pve-01/apt/history";

afterEach(() => {
  vi.unstubAllGlobals();
});

// The list shows a transaction's command, summary and status; selecting one
// shows the packages it changed.
it("lists the transactions and shows the packages of the selected one", async () => {
  stubApi({
    [HISTORY]: {
      items: [
        {
          "command-line": "apt-get dist-upgrade",
          "start-index": 0,
          "start-time": 1764100000,
          "end-time": 1764100042,
          packages: [
            {
              action: "upgrade",
              package: "pve-manager",
              "old-version": "9.3.0",
              "new-version": "9.3.1",
            },
          ],
        },
      ],
      total: 1,
    },
  });
  const user = setupUser();
  renderWithProviders(<AptHistoryView host={HOST} />);
  await user.click(await screen.findByText("apt-get dist-upgrade"));
  expect(screen.getAllByText("1 upgraded").length).toBeGreaterThan(0);
  expect(
    await screen.findByRole("cell", { name: "9.3.1" }),
  ).toBeInTheDocument();
});
