import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import { makeNode } from "@/test/cluster.fixtures";
import { stubApi } from "@/test/fetch-stub";
import { renderWithProviders } from "@/test/test-utils";
import { NodeHardwarePanel } from "./NodeHardwarePanel";

const STATUS = "/api/v1/clusters/c1/nodes/pve-01/status";

afterEach(() => {
  vi.unstubAllGlobals();
});

function value(label: string): HTMLElement | null {
  const term = screen.getByText(label, { selector: "dt" });
  return term.nextElementSibling instanceof HTMLElement
    ? term.nextElementSibling
    : null;
}

describe("NodeHardwarePanel", () => {
  // Proxmox's cores is every socket's cores together, and the collector stores
  // threads per core; KSM sharing is read from the node while it is online.
  it.each([
    { status: "online", ksm: "1.0 GiB", reads: 1 },
    { status: "offline", ksm: "—", reads: 0 },
  ])(
    "on an $status node: cores per socket, threads per core, KSM $ksm",
    async ({ status, ksm, reads }) => {
      const api = stubApi({
        [STATUS]: { kversion: "", ksm: { shared: 1 << 30 } },
      });
      renderWithProviders(
        <NodeHardwarePanel
          node={makeNode({
            name: "pve-01",
            status,
            cpu_cores: 24,
            cpu_sockets: 2,
            cpu_threads: 2,
          })}
        />,
      );

      expect(value("Cores")).toHaveTextContent("24 (12 per socket)");
      expect(value("Threads")).toHaveTextContent("2 per core");
      await waitFor(() => {
        expect(value("KSM sharing")).toHaveTextContent(ksm);
      });
      expect(api.sent.filter((r) => r === `GET ${STATUS}`)).toHaveLength(reads);
    },
  );
});
