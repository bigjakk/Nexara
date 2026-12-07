import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { MonitorTab } from "./MonitorTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

describe("MonitorTab", () => {
  it("posts the command, prints the answer or the refusal, and recalls history with the arrow keys", async () => {
    vi.mocked(apiClient.post)
      .mockResolvedValueOnce({ output: "QEMU 9.2.0\n" })
      .mockRejectedValueOnce(
        new ApiClientError(400, {
          error: "bad_request",
          message: "root-only command 'migrate'",
        }),
      );
    renderWithProviders(<MonitorTab clusterId="c1" vmId="v1" />);
    const user = userEvent.setup();
    const input = screen.getByLabelText("Monitor command");

    await user.type(input, "info version{Enter}");
    await waitFor(() => {
      expect(screen.getByRole("log")).toHaveTextContent("QEMU 9.2.0");
    });
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/vms/v1/monitor",
      { command: "info version" },
    );

    await user.type(input, "migrate x{Enter}");
    await waitFor(() => {
      expect(screen.getByRole("log")).toHaveTextContent(
        "root-only command 'migrate'",
      );
    });

    await user.type(input, "{ArrowUp}");
    expect(input).toHaveValue("migrate x");
    await user.type(input, "{ArrowUp}");
    expect(input).toHaveValue("info version");
    await user.type(input, "{ArrowDown}{ArrowDown}");
    expect(input).toHaveValue("");
  });
});
