import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { GuestTags } from "./GuestTags";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// One wiring test: the cluster's tag-style reaches the chips (the logic is in tag-style.test.ts).
describe("GuestTags", () => {
  it("draws the datacenter's order, shape and colour override", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({
      "tag-style": {
        shape: "dense",
        ordering: "config",
        "color-map": "tag02:204080",
      },
    });
    renderWithProviders(<GuestTags tags="tag02;tag01" clusterId="c1" />);
    const first = await screen.findByText("tag02");
    await waitFor(() => {
      expect(first).toHaveAttribute("data-tag-shape", "dense");
    });
    expect(first).toHaveStyle({ backgroundColor: "rgb(32, 64, 128)" });
    const chips = screen.getAllByText(/^tag0/);
    expect(chips.map((c) => c.textContent)).toEqual(["tag02", "tag01"]);
  });
});
