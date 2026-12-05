import { afterEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { createTestQueryClient, createWrapper } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { useSDNZones, type SDNListView } from "./network-queries";

afterEach(() => {
  vi.unstubAllGlobals();
});

// Each view reads its own URL under its own key, so the running list never
// answers for the plain or the pending one.
describe("an SDN list's view", () => {
  it.each([
    ["plain", "/api/v1/clusters/c1/sdn/zones"],
    ["pending", "/api/v1/clusters/c1/sdn/zones?pending=1"],
    ["running", "/api/v1/clusters/c1/sdn/zones?running=1"],
  ] as [SDNListView, string][])("%s reads %s", async (view, url) => {
    const api = stubApi({
      [url]: listOf([{ zone: "zone01", type: "simple" }]),
    });
    const client = createTestQueryClient({ keepCache: true });
    const { result } = renderHook(() => useSDNZones("c1", view), {
      wrapper: createWrapper({ client, router: false }),
    });
    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    expect(api.sent).toEqual([`GET ${url}`]);
    const keys = client
      .getQueryCache()
      .getAll()
      .map((q) => q.queryKey);
    expect(keys).toEqual([
      view === "plain" ? ["sdn", "zones", "c1"] : ["sdn", "zones", "c1", view],
    ]);
  });
});
