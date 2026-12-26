import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { NodeSubscriptionActions } from "./NodeSubscriptionActions";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const URL_SUB = "/api/v1/clusters/c1/nodes/pve-01/subscription";
const KEY = "pve2c-0123456789";

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(apiClient.put).mockResolvedValue({ status: "active" });
  vi.mocked(apiClient.post).mockResolvedValue({ status: "active" });
  vi.mocked(apiClient.delete).mockResolvedValue({ status: "notfound" });
});

// Upload sends the key from a password field, leaves it in no cache and has the
// node list, which shows the support level, read again. Check posts, and Remove
// deletes only after Proxmox's own question is answered.
it("uploads, checks and removes the key, asking before the removal", async () => {
  const user = setupUser();
  const { queryClient } = renderWithProviders(
    <NodeSubscriptionActions clusterId="c1" nodeName="pve-01" />,
  );
  const readAgain = vi.spyOn(queryClient, "invalidateQueries");

  await user.click(screen.getByRole("button", { name: "Upload key" }));
  const field = screen.getByLabelText("Subscription Key");
  expect(field).toHaveAttribute("type", "password");
  await user.type(field, KEY);
  await user.click(
    screen.getAllByRole("button", { name: "Upload key" }).at(-1) as HTMLElement,
  );
  expect(vi.mocked(apiClient.put)).toHaveBeenCalledWith(URL_SUB, { key: KEY });
  await vi.waitFor(() => {
    expect(screen.queryByLabelText("Subscription Key")).toBeNull();
  });
  await vi.waitFor(() => {
    expect(
      JSON.stringify(
        queryClient
          .getMutationCache()
          .getAll()
          .map((m) => m.state.variables),
      ),
    ).not.toContain(KEY);
  });

  expect(readAgain).toHaveBeenCalledWith({
    queryKey: ["clusters", "c1", "nodes"],
  });

  await user.click(screen.getByRole("button", { name: "Check" }));
  expect(vi.mocked(apiClient.post)).toHaveBeenCalledWith(URL_SUB);
  await user.click(screen.getByRole("button", { name: "Remove" }));
  await screen.findByText(
    "Are you sure you want to remove the subscription key?",
  );
  expect(vi.mocked(apiClient.delete)).not.toHaveBeenCalled();
  await user.click(
    screen.getAllByRole("button", { name: "Remove" }).at(-1) as HTMLElement,
  );
  await vi.waitFor(() => {
    expect(vi.mocked(apiClient.delete)).toHaveBeenCalledWith(URL_SUB);
  });
});
