import { afterEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";

import { makeNode } from "@/test/cluster.fixtures";
import { stubApi } from "@/test/fetch-stub";
import { renderWithProviders } from "@/test/test-utils";
import { NodeSystemPanel } from "./NodeSystemPanel";

const NODE = "/api/v1/clusters/c1/nodes/pve-01";
const KVERSION =
  "Linux 6.8.12-4-pve #1 SMP PREEMPT_DYNAMIC PMX 6.8.12-4 (2024-11-06T15:04Z)";

afterEach(() => {
  vi.unstubAllGlobals();
});

function value(label: string): HTMLElement | null {
  const term = screen.getByText(label, { selector: "dt" });
  return term.nextElementSibling instanceof HTMLElement
    ? term.nextElementSibling
    : null;
}

function renderPanel(reads: Record<string, unknown>) {
  stubApi(reads);
  renderWithProviders(
    <NodeSystemPanel
      clusterId="c1"
      node={makeNode({ name: "pve-01", kernel_version: "stored kernel" })}
      canEdit={false}
    />,
  );
}

describe("NodeSystemPanel", () => {
  // Kernel and Boot mode as Proxmox's Summary renders the node's status
  // (pve-manager node/StatusView.js); a node too old to send current-kernel
  // shows its kversion, and a read that fails the stored kernel.
  it.each([
    {
      name: "a node reporting both",
      status: {
        kversion: KVERSION,
        "current-kernel": {
          sysname: "Linux",
          release: "6.8.12-4-pve",
          version: "#1 SMP PREEMPT_DYNAMIC PMX 6.8.12-4 (2024-11-06T15:04Z)",
          machine: "x86_64",
        },
        "boot-info": { mode: "efi", secureboot: true },
      },
      kernel: "Linux 6.8.12-4-pve (2024-11-06T15:04Z)",
      boot: "EFI (Secure Boot)",
    },
    {
      name: "a node without current-kernel",
      status: { kversion: KVERSION, "boot-info": { mode: "legacy-bios" } },
      kernel: KVERSION,
      boot: "Legacy BIOS",
    },
    {
      name: "a failed read",
      status: undefined,
      kernel: "stored kernel",
      boot: "—",
    },
  ])(
    "shows Kernel and Boot mode for $name",
    async ({ status, kernel, boot }) => {
      renderPanel(status ? { [`${NODE}/status`]: status } : {});

      await waitFor(() => {
        expect(value("Kernel")).toHaveTextContent(kernel);
      });
      expect(value("Boot mode")).toHaveTextContent(boot);
    },
  );

  // The subscription as Proxmox's Subscription panel shows it (pve-manager
  // node/Subscription.js), Proxmox's message saying why one is not active.
  // A node without one answers only status, message and url.
  const DETAILS = ["Type", "Sockets", "Next due date", "Last checked"];
  it.each([
    {
      name: "an active subscription",
      answer: {
        status: "active",
        level: "c",
        productname: "Proxmox VE Community Subscription 2 CPUs/year",
        sockets: 2,
        checktime: 1767225600,
        nextduedate: "2027-01-01",
        regdate: "2026-01-01 00:00:00",
      },
      shows: /^active \(c\)$/,
      details: DETAILS,
    },
    {
      name: "no subscription",
      answer: { status: "notfound", message: "There is no subscription key" },
      shows: /^notfound\s*There is no subscription key$/,
      details: [],
    },
  ])("shows $name", async ({ answer, shows, details }) => {
    renderPanel({ [`${NODE}/subscription`]: answer });

    await waitFor(() => {
      expect(value("Subscription")).toHaveTextContent(shows);
    });
    expect(
      DETAILS.filter((l) => screen.queryByText(l, { selector: "dt" })),
    ).toEqual(details);
  });

  // Server time is the node's own clock, its time read's localtime.
  it("shows the node's clock as its Server time", async () => {
    renderPanel({
      [`${NODE}/time`]: {
        timezone: "Etc/UTC",
        time: 1_767_272_645,
        localtime: 1_767_272_645,
      },
    });

    await waitFor(() => {
      expect(value("Server time")).toHaveTextContent("2026-01-01 13:04:05");
    });
  });

  // Between reads the clock runs on, as Proxmox's does, a second at a time.
  it("ticks the Server time each second between reads", async () => {
    vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
    try {
      renderPanel({
        [`${NODE}/time`]: {
          timezone: "Etc/UTC",
          time: 1_767_272_645,
          localtime: 1_767_272_645,
        },
      });
      await vi.waitFor(() => {
        expect(value("Server time")).toHaveTextContent("2026-01-01 13:04:05");
      });
      act(() => {
        vi.advanceTimersByTime(3000);
      });
      expect(value("Server time")).toHaveTextContent("2026-01-01 13:04:08");
    } finally {
      vi.useRealTimers();
    }
  });
});
