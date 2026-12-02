import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { useConsoleStore } from "@/stores/console-store";
import { PBSShellButton } from "./PBSShellButton";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const SERVER = {
  id: "p1",
  name: "pbs01",
  api_url: "https://192.0.2.20:8007",
  token_id: "nexara@pbs!token01",
  tls_fingerprint: "",
  cluster_id: null,
  created_at: "",
  updated_at: "",
};

function mount(version: string, release: string) {
  vi.mocked(apiClient.list).mockResolvedValue([SERVER]);
  vi.mocked(apiClient.get).mockResolvedValue({
    version,
    release,
    repoid: "0123abcd",
    status: null,
    status_refused: true,
  });
  renderWithProviders(<PBSShellButton pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
  useConsoleStore.getState().resetSession();
});

describe("PBSShellButton", () => {
  it("opens the server's shell in the floating console", async () => {
    mount("4.2", "14");
    const button = screen.getByRole("button", { name: "Shell" });
    await vi.waitFor(() => {
      expect(apiClient.get).toHaveBeenCalled();
    });

    await userEvent.click(button);

    const { tabs, windowMode } = useConsoleStore.getState();
    expect(tabs).toMatchObject([
      { type: "pbs_shell", pbsServerId: "p1", node: "localhost" },
    ]);
    expect(windowMode).toBe("floating");
  });

  it("is off below PBS 4.0.20, and says why", async () => {
    mount("4.0", "19");

    const button = await screen.findByRole("button", {
      name: /PBS before 4\.0\.20/,
    });
    expect(button).toBeDisabled();
  });
});
