import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { TagEditButton } from "./TagEditButton";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

// One wiring test: the editor suggests allowed-tags, saves with the digest, and an emptied list is a delete.
describe("TagEditButton", () => {
  it("adds a suggested tag, then empties the tags with delete=tags", async () => {
    vi.mocked(apiClient.get).mockImplementation((path: string) =>
      Promise.resolve(
        path.endsWith("/options")
          ? { "allowed-tags": ["tag01", "tag02"] }
          : { tags: "tag02", digest: "d1" },
      ),
    );
    vi.mocked(apiClient.put).mockResolvedValue({ status: "ok" });
    const user = userEvent.setup();
    renderWithProviders(
      <TagEditButton clusterId="c1" vmId="v1" kind="vm" name="linux01" />,
    );
    await user.click(screen.getByRole("button", { name: "Edit tags" }));
    await user.click(await screen.findByPlaceholderText("Add a tag"));
    await user.click(await screen.findByRole("button", { name: "tag01" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/vms/v1/config",
        { fields: { tags: "tag02;tag01", digest: "d1" } },
      );
    });

    vi.mocked(apiClient.put).mockClear();
    await user.click(screen.getByRole("button", { name: "Edit tags" }));
    await user.click(
      await screen.findByRole("button", { name: "Remove tag tag02" }),
    );
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/vms/v1/config",
        { fields: { delete: "tags", digest: "d1" } },
      );
    });
  });

  it("writes nothing when Save finds the tags unchanged", async () => {
    vi.mocked(apiClient.get).mockResolvedValue({ tags: "tag02", digest: "d1" });
    vi.mocked(apiClient.put).mockClear();
    const user = userEvent.setup();
    renderWithProviders(
      <TagEditButton clusterId="c1" vmId="v1" kind="vm" name="linux01" />,
    );
    await user.click(screen.getByRole("button", { name: "Edit tags" }));
    await user.click(await screen.findByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    });
    expect(apiClient.put).not.toHaveBeenCalled();
  });
});
