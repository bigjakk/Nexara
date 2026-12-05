import { describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { GuestAgentDetails } from "./GuestAgentDetails";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// Each row is its own agent read: one the agent blocks drops that row, not the card.
describe("GuestAgentDetails", () => {
  it("shows the rows the agent answers and omits the one it blocks", async () => {
    const answers: Record<string, unknown> = {
      "get-fsinfo": [
        {
          name: "sda1",
          mountpoint: "/",
          type: "ext4",
          "used-bytes": 1073741824,
          "total-bytes": 4294967296,
        },
      ],
      "get-timezone": { zone: "UTC", offset: 0 },
      "fsfreeze-status": "frozen",
    };
    vi.mocked(apiClient.get).mockImplementation((path: string) => {
      const command = path.split("/").pop() ?? "";
      if (!(command in answers)) {
        // What Proxmox sends for a command qemu-ga refuses: 200 and an error object.
        return Promise.resolve({
          running: true,
          result: { error: { class: "CommandNotFound", desc: "disabled" } },
        });
      }
      return Promise.resolve({ running: true, result: answers[command] });
    });
    renderWithProviders(<GuestAgentDetails clusterId="c1" vmId="v1" />);

    expect(await screen.findByText("UTC")).toBeInTheDocument();
    expect(screen.getByText("/")).toBeInTheDocument();
    expect(screen.getByText(/Frozen/)).toBeInTheDocument();
    expect(screen.queryByText("Logged-in users")).not.toBeInTheDocument();
  });
});
