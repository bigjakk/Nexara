import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { SubscriptionTab } from "./SubscriptionTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const KEY = "pbsc-0123456789";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:pbs", "manage:pbs");
  vi.mocked(apiClient.get).mockResolvedValue({
    status: "notfound",
    message: "There is no subscription key",
    signed: false,
  });
  vi.mocked(apiClient.list).mockResolvedValue([]);
  vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
});

describe("SubscriptionTab", () => {
  it("uploads the key, and the field is empty when the dialog is reopened", async () => {
    const user = setupUser();
    const { queryClient } = renderWithProviders(<SubscriptionTab pbsId="p1" />);

    await user.click(await screen.findByRole("button", { name: "Upload key" }));
    const field = screen.getByLabelText("Subscription key");
    expect(field).toHaveAttribute("type", "password");
    await user.type(field, KEY);
    await user.click(
      screen
        .getAllByRole("button", { name: "Upload key" })
        .at(-1) as HTMLElement,
    );

    expect(vi.mocked(apiClient.put)).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/subscription",
      { key: KEY },
    );
    await user.click(await screen.findByRole("button", { name: "Upload key" }));
    expect(screen.getByLabelText("Subscription key")).toHaveValue("");
    // The key is not kept in the mutation cache once the dialog is gone.
    expect(
      JSON.stringify(
        queryClient
          .getMutationCache()
          .getAll()
          .map((m) => m.state.variables),
      ),
    ).not.toContain(KEY);
  });
});
