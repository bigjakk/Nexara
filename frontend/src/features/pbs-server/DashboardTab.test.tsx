import { expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { DashboardTab } from "./DashboardTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// The Days field can be emptied to type a new number; leaving it restores the days in force.
it("lets the Days to show field be emptied while it is typed in", async () => {
  const user = setupUser();
  grantPermissions("view:backup");
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/node-status")
        ? { version: "4.2", release: "14", repoid: "", status: null }
        : { days: 30, counts: {}, longest: [], truncated: false },
    ),
  );
  vi.mocked(apiClient.page).mockResolvedValue({ items: [], total: 0 });
  renderWithProviders(<DashboardTab pbsId="p1" />);

  const field = await screen.findByLabelText("Days to show");
  await user.clear(field);
  expect(field).toHaveValue(null);
  await user.type(field, "7");
  expect(field).toHaveValue(7);
  await user.clear(field);
  await user.tab();
  expect(field).toHaveValue(7);
});
