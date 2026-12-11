import { afterEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient } from "@tanstack/react-query";
import { createTestQueryClient, createWrapper } from "@/test/test-utils";
import { listOf, stubApi } from "@/test/fetch-stub";
import { useFirewallRules } from "./firewall-rule-queries";
import {
  useSDNControllers,
  useSDNVNets,
  useSDNZones,
  type SDNListView,
} from "./network-queries";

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

// The app's 5-minute default would keep a list that Proxmox's own UI changed
// until a full reload; opening the view again must ask again.
describe("an SDN list reopened", () => {
  it.each([
    ["zones", useSDNZones, "/api/v1/clusters/c1/sdn/zones"],
    ["vnets", useSDNVNets, "/api/v1/clusters/c1/sdn/vnets"],
    ["controllers", useSDNControllers, "/api/v1/clusters/c1/sdn/controllers"],
  ] as const)("%s are read again", async (_name, hook, url) => {
    const api = stubApi({ [url]: listOf([]) });
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: 5 * 60_000 } },
    });
    const wrapper = createWrapper({ client, router: false });
    for (let i = 1; i <= 2; i++) {
      const { result, unmount } = renderHook(() => hook("c1"), { wrapper });
      await waitFor(() => {
        expect(api.sent).toHaveLength(i);
        expect(result.current.isSuccess).toBe(true);
      });
      unmount();
    }
  });
});

// A rule list is read again each time its grid mounts: a rule another admin or
// a template apply removed must not stay on show for the 5-minute default.
it("reads a rule list again on every mount", async () => {
  const url = "/api/v1/clusters/c1/firewall/rules";
  const api = stubApi({ [url]: listOf([]) });
  // The app's own default, which the shared test client leaves at 0.
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 5 * 60_000 } },
  });
  const ref = { ruleSet: "cluster", clusterId: "c1", id: "" } as const;
  for (let i = 0; i < 2; i++) {
    const { result, unmount } = renderHook(() => useFirewallRules(ref), {
      wrapper: createWrapper({ client, router: false }),
    });
    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    unmount();
  }
  expect(api.sent).toEqual([`GET ${url}`, `GET ${url}`]);
});
