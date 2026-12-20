import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { useAuthStore } from "@/stores/auth-store";
import { useTwoFactorTipStore } from "@/stores/two-factor-tip-store";
import { renderWithProviders } from "@/test/test-utils";
import { TwoFactorRecommendedDot } from "./TwoFactorRecommendedDot";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const mockedGet = vi.mocked(apiClient.get);
const MARKER = /Two-factor authentication recommended/;
const ADMIN_LEVEL = ["manage:user", "manage:role"];

// Admin-level is isAdmin (manage:user and manage:role, install-wide). Anyone
// else, or an admin who dismissed it, is not even asked for their 2FA status.
describe("TwoFactorRecommendedDot", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it.each([
    { who: "an admin without 2FA", totpOn: false, shown: true },
    { who: "an admin with 2FA", totpOn: true, shown: false },
    { who: "an admin who dismissed it", dismissed: ["user-1"], asks: false },
    { who: "an admin of one cluster only", global: [], asks: false },
    { who: "one who cannot manage roles", held: ["manage:user"], asks: false },
  ])(
    "$who",
    async ({
      held = ADMIN_LEVEL,
      global = held,
      totpOn = false,
      dismissed = [] as string[],
      shown = false,
      asks = true,
    }) => {
      useAuthStore.setState({
        user: {
          id: "user-1",
          email: "alice@example.com",
          display_name: "Alice",
          role: "user",
        },
        permissions: held,
        globalPermissions: global,
      });
      useTwoFactorTipStore.setState({ dismissed });
      mockedGet.mockResolvedValue({
        enabled: totpOn,
        recovery_codes_remaining: 10,
      });

      const { queryClient } = renderWithProviders(<TwoFactorRecommendedDot />);

      if (shown) {
        expect(await screen.findByText(MARKER)).toBeInTheDocument();
      } else {
        if (asks) {
          await waitFor(() => {
            expect(queryClient.getQueryState(["totp", "status"])?.status).toBe(
              "success",
            );
          });
        }
        expect(screen.queryByText(MARKER)).not.toBeInTheDocument();
      }
      expect(mockedGet).toHaveBeenCalledTimes(asks ? 1 : 0);
    },
  );
});
