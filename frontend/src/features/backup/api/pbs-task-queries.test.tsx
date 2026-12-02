import { afterEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { createTestQueryClient, createWrapper } from "@/test/test-utils";
import { useFollowPBSTask } from "./pbs-task-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const UPID =
  "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:verify:datastore01:alice@pbs:";

afterEach(() => {
  vi.useRealTimers();
});

// Following a running task takes one read a tick, the log's, and its active says
// when to stop: then the status is read again for how it ended, and nothing more.
describe("useFollowPBSTask", () => {
  it("reads the log with test_status each tick, and stops once active is false", async () => {
    vi.useFakeTimers();
    const lines = [{ n: 1, t: "verifying" }];
    vi.mocked(apiClient.page)
      .mockResolvedValueOnce({ items: lines, total: 1, active: true } as never)
      .mockResolvedValueOnce({ items: lines, total: 1, active: true } as never)
      .mockResolvedValue({ items: lines, total: 1, active: false } as never);
    vi.mocked(apiClient.get)
      .mockResolvedValueOnce({ status: "running" })
      .mockResolvedValue({ status: "stopped", exitstatus: "OK" });

    const client = createTestQueryClient({ keepCache: true });
    const { result } = renderHook(() => useFollowPBSTask("p1", UPID), {
      wrapper: createWrapper({ client, router: false }),
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000);
    });

    // Two ticks saw it running, the third saw it end, and its closing re-read
    // is the fourth: no further poll after that.
    const logCalls = vi
      .mocked(apiClient.page)
      .mock.calls.map((c) => String(c[0]));
    expect(logCalls.length).toBe(4);
    expect(logCalls.every((p) => p.endsWith("/log?test_status=true"))).toBe(
      true,
    );
    expect(result.current.data?.status).toBe("stopped");
  });
});
