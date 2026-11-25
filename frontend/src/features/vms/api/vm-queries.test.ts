import { describe, expect, it, vi, beforeEach } from "vitest";
import { renderHook, waitFor, act } from "@testing-library/react";
import { onlineManager } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, createWrapper } from "@/test/test-utils";

import { useDetachDisk, useSuggestedVMID } from "./vm-queries";

const CLUSTER = "c0000000-0000-4000-8000-000000000001";
const OTHER_CLUSTER = "c0000000-0000-4000-8000-000000000002";
const VM = "d0000000-0000-4000-8000-000000000001";

const postMock = vi.fn();

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    post: (path: string, body: unknown) => postMock(path, body) as unknown,
  }),
);

// A detach can free a storage volume — an unusedN or vmstate key, or a
// cloud-init drive — so it leaves the same views stale that a disk move does.
//
// Asserted on the query CACHE, not on the invalidateQueries calls: a key is
// invalidated by any call whose key is a prefix of it (the resource-list call
// on ["clusters", id, "vms"] already reaches this VM's config), so what the
// user gets is which queries end up stale, not which calls were made.
describe("useDetachDisk", () => {
  beforeEach(() => {
    postMock.mockReset();
  });

  it("marks the VM's config, the storage views and the resource lists stale, and nothing else", async () => {
    postMock.mockResolvedValue({ upid: "", status: "completed" });
    const client = createTestQueryClient({ keepCache: true });
    const stale = {
      "the VM's config": ["clusters", CLUSTER, "vms", VM, "config"],
      "the storage list": ["clusters", CLUSTER, "storage"],
      // Where the freed volume is listed.
      "a storage's content": [
        "clusters",
        CLUSTER,
        "storage",
        "store01",
        "content",
      ],
      "the VM list": ["clusters", CLUSTER, "vms"],
      "the container list": ["clusters", CLUSTER, "containers"],
      "the VMID set": ["clusters", CLUSTER, "vmids"],
    };
    const fresh = {
      "the cluster's nodes": ["clusters", CLUSTER, "nodes"],
      "another cluster's storage": ["clusters", OTHER_CLUSTER, "storage"],
    };
    for (const key of [...Object.values(stale), ...Object.values(fresh)]) {
      client.setQueryData(key, {});
    }
    const { result } = renderHook(() => useDetachDisk(), {
      wrapper: createWrapper({ client, router: false }),
    });

    act(() => {
      result.current.mutate({ clusterId: CLUSTER, vmId: VM, disk: "unused0" });
    });
    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });

    expect(postMock).toHaveBeenCalledWith(
      `/api/v1/clusters/${CLUSTER}/vms/${VM}/disks/detach`,
      { disk: "unused0" },
    );
    for (const [name, key] of Object.entries(stale)) {
      expect(client.getQueryState(key)?.isInvalidated, name).toBe(true);
    }
    // A hook that invalidated everything would pass every line above.
    for (const [name, key] of Object.entries(fresh)) {
      expect(client.getQueryState(key)?.isInvalidated, name).toBe(false);
    }
  });
});

// Proxmox's suggestion follows the cluster's next-id range and 9.3's Unique; the
// lowest ID the inventory leaves free only stands in when Proxmox cannot be asked.
describe("useSuggestedVMID", () => {
  const used = new Set([100, 101]);
  const wrapper = createWrapper({ router: false });

  it.each([
    { what: "Proxmox's suggestion", answer: { vmid: 5000 }, want: 5000 },
    {
      what: "the lowest unused ID for an answer with no VMID",
      answer: [],
      want: 102,
    },
    {
      what: "the lowest unused ID when the ask fails",
      answer: new Error("502"),
      want: 102,
    },
  ])("offers $what", async ({ answer, want }) => {
    vi.mocked(apiClient.get).mockImplementation(() =>
      answer instanceof Error
        ? Promise.reject(answer)
        : Promise.resolve(answer),
    );
    const { result } = renderHook(() => useSuggestedVMID(CLUSTER, true, used), {
      wrapper,
    });
    await waitFor(() => {
      expect(result.current).toBe(want);
    });
  });

  // A reopened dialog must not fill in the last answer: a guest made since may have it.
  // Offline, the reopen's ask is paused with that answer still cached.
  it.each([{ offline: false }, { offline: true }])(
    "asks again on every open and offers nothing until the new answer is in (offline: $offline)",
    async ({ offline }) => {
      let next = 5000;
      vi.mocked(apiClient.get).mockImplementation(() =>
        Promise.resolve({ vmid: next }),
      );
      const { result, rerender } = renderHook(
        ({ open }) => useSuggestedVMID(CLUSTER, open, used),
        { initialProps: { open: true }, wrapper },
      );
      await waitFor(() => {
        expect(result.current).toBe(5000);
      });
      rerender({ open: false });
      next = 5001;
      onlineManager.setOnline(!offline);
      try {
        rerender({ open: true });
        expect(result.current).toBeUndefined();
        onlineManager.setOnline(true);
        await waitFor(() => {
          expect(result.current).toBe(5001);
        });
      } finally {
        onlineManager.setOnline(true);
      }
    },
  );
});
