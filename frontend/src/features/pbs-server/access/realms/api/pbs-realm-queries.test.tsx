import { describe, expect, it, vi } from "vitest";
import { renderHook, waitFor, act } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { apiClient } from "@/lib/api-client";
import { useCreatePBSDirectoryRealm } from "./pbs-realm-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// The app's default mutation retention (not the test client's) holds a body with
// a bind password in the cache; a secret-carrying mutation keeps none.
describe("realm mutations that carry a secret", () => {
  it("leave nothing in the mutation cache once they settle", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({ status: "created" });
    const client = new QueryClient();
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result, unmount } = renderHook(
      () => useCreatePBSDirectoryRealm("p1", "ldap"),
      {
        wrapper,
      },
    );
    await act(async () => {
      await result.current.mutateAsync({
        realm: "realm02",
        password: "pw-sentinel",
      });
    });
    unmount();
    await waitFor(() => {
      expect(client.getMutationCache().getAll()).toHaveLength(0);
    });
  });
});
