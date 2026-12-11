import { describe, it, expect, vi } from "vitest";
import { act, renderHook, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, createWrapper } from "@/test/test-utils";
import { useContainerInterfaces } from "./container-interfaces-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A node that answers 501 never gives data, so each refetch went back to
// pending and the error banner blinked out until the answer came again.
describe("useContainerInterfaces", () => {
  it("keeps its error standing while the next read is in flight", async () => {
    vi.mocked(apiClient.list)
      .mockRejectedValueOnce(new Error("not implemented"))
      .mockReturnValue(new Promise(() => undefined));
    const client = createTestQueryClient();
    const { result } = renderHook(
      () => useContainerInterfaces("c1", "101", true),
      { wrapper: createWrapper({ client }) },
    );
    await waitFor(() => {
      expect(result.current.isError).toBe(true);
    });

    act(() => {
      void client.refetchQueries();
    });
    await waitFor(() => {
      expect(apiClient.list).toHaveBeenCalledTimes(2);
    });
    expect(result.current.isError).toBe(true);
  });
});
