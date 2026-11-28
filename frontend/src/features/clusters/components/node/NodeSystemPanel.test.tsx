import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";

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
});
