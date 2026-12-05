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

// A downgrade's Changelog asks for the entries it reverted: from the new
// version, to the old one.
it("a downgrade's Changelog reads from the new version to the old", async () => {
  const NODE = "/api/v1/clusters/c1/nodes/pve-01/apt";
  const entry = {
    package: "pkg",
    version: "2.0",
    distributions: "bookworm",
    changes: "  * a change",
  };
  const api = stubApi({
    [`${NODE}/history`]: {
      items: [
        {
          "command-line": "apt-get install pkg=1.0",
          "start-index": 0,
          "start-time": 1764100000,
          "end-time": 1764100005,
          packages: [
            {
              action: "downgrade",
              package: "pkg",
              "old-version": "2.0",
              "new-version": "1.0",
            },
          ],
        },
      ],
      total: 1,
    },
    [`${NODE}/installed-changelog?name=pkg&since_version=1.0&to_version=2.0`]: {
      items: [entry],
      total: 1,
    },
    [`${NODE}/installed-changelog?name=pkg`]: { items: [entry], total: 1 },
  });
  const user = setupUser();
  renderWithProviders(<AptHistoryView host={HOST} />);
  await user.click(await screen.findByText("apt-get install pkg=1.0"));
  await user.click(
    await screen.findByRole("button", { name: "Changelog of pkg" }),
  );
  expect(await screen.findByText(/a change/)).toBeInTheDocument();
  expect(api.sent).toContain(
    `GET ${NODE}/installed-changelog?name=pkg&since_version=1.0&to_version=2.0`,
  );
});
