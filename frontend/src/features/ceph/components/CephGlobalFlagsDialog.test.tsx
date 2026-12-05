import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { CephGlobalFlagsDialog } from "./CephGlobalFlagsDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const PUT = "/api/v1/clusters/c1/ceph/flags";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:ceph", "manage:ceph");
  vi.mocked(apiClient.put).mockResolvedValue({ upid: "UPID:pve-01:x" });
  vi.mocked(apiClient.get).mockResolvedValue({
    flags: [
      { name: "noout", description: "No auto out.", value: true },
      { name: "nodeep-scrub", description: "No deep scrub.", value: false },
      { name: "pause", description: "Pauses I/O.", value: false },
    ],
    rolling_update_running: true,
  });
});

async function open() {
  const user = setupUser();
  renderWithProviders(
    <CephGlobalFlagsDialog clusterId="c1" onClose={vi.fn()} />,
  );
  await screen.findByRole("checkbox", { name: "noout" });
  return user;
}

// 12.19: Apply sends only the flag that was toggled; a flag that holds Ceph
// back, and clearing noout under a running rolling update, ask first.
describe("CephGlobalFlagsDialog", () => {
  it("sends one toggled flag and nothing else", async () => {
    const user = await open();
    await user.click(screen.getByRole("checkbox", { name: "nodeep-scrub" }));
    await user.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(PUT, { "nodeep-scrub": true });
    });
  });

  it("sends nothing for a flag put back as it was", async () => {
    const user = await open();
    const box = screen.getByRole("checkbox", { name: "nodeep-scrub" });
    await user.click(box);
    await user.click(box);
    expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled();
  });

  it.each([
    { flag: "noout", text: /A rolling update is running/, sent: false },
    {
      flag: "pause",
      text: /pause stops ALL client reads and writes/,
      sent: true,
    },
  ])("asks before $flag changes", async ({ flag, text, sent }) => {
    const user = await open();
    await user.click(screen.getByRole("checkbox", { name: flag }));
    await user.click(screen.getByRole("button", { name: "Apply" }));
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(apiClient.put).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Apply anyway" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(PUT, { [flag]: sent });
    });
  });
});
