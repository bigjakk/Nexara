import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { CustomCertificateDialog } from "./CustomCertificateDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () =>
  (await import("@/test/mocks")).everyKindOfToastMock(),
);

const CLUSTER = "cccccccc-0000-0000-0000-000000000002";

beforeEach(() => {
  vi.clearAllMocks();
});

// The key goes in the request body only, the flags are Proxmox's own window's, and
// once the upload settles no mutation (which holds the key) is kept.
describe("CustomCertificateDialog", () => {
  it("uploads the chain and key with restart, warns when the node is the pinned one, and keeps nothing", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({
      affects_pin: "may",
      affects_failover: true,
      restarted: true,
    });
    const user = userEvent.setup();
    const { queryClient } = renderWithProviders(
      <CustomCertificateDialog
        clusterId={CLUSTER}
        target={{ node: "pve-01", replaces: true }}
        onClose={vi.fn()}
      />,
    );
    expect(
      screen.getByText(/Edit cluster → Re-fetch certificate/),
    ).toBeTruthy();

    await user.type(screen.getByLabelText("Private key"), "K");
    await user.click(screen.getByLabelText("Certificate chain"));
    await user.paste("CHAIN");
    await user.click(
      screen.getByRole("button", { name: "Upload certificate" }),
    );

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        `/api/v1/clusters/${CLUSTER}/nodes/pve-01/certificates/custom`,
        { certificates: "CHAIN", key: "K", force: true, restart: true },
      );
    });
    await waitFor(() => {
      expect(toast.warning).toHaveBeenCalledTimes(1);
    });
    await waitFor(() => {
      expect(queryClient.getMutationCache().getAll()).toHaveLength(0);
    });
  });
});
