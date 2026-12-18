import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { renderHook } from "@testing-library/react";
import { toast } from "sonner";
import { apiClient, ApiClientError, clearTokens } from "@/lib/api-client";
import { makeVM } from "@/test/cluster.fixtures";
import { createWrapper } from "@/test/test-utils";
import { NEW_GUEST_LOOK_MS, useFileNewGuest } from "./folder-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const GUEST = makeVM({ id: "guest-01", vmid: 105, name: "linux01" });
const MADE = { status: "stopped", exit_status: "OK" };
const DENIED = new ApiClientError(403, {
  error: "forbidden",
  message: "permission denied",
});

beforeEach(() => {
  vi.resetAllMocks();
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

/** Files guest 105 into folder01, and gives it all the looks it takes. */
async function fileGuest105() {
  const { result } = renderHook(useFileNewGuest, {
    wrapper: createWrapper({ router: false }),
  });
  result.current("c1", "UPID:pve-01:x", 105, { id: "f1", name: "folder01" });
  await vi.advanceTimersByTimeAsync(NEW_GUEST_LOOK_MS * 12);
}

/** The toasts raised, as "<kind>: <text>". */
function said() {
  return (["warning", "error"] as const).flatMap((kind) =>
    vi
      .mocked(toast[kind])
      .mock.calls.map((call) => `${kind}: ${call[0] as string}`),
  );
}

// Its dialog may be closed by then: the guest is filed once the create task has
// succeeded and the collector has added it, here each at the second look.
it("files the new guest once its task has made it", async () => {
  vi.mocked(apiClient.get)
    .mockResolvedValueOnce({ status: "running", exit_status: "" })
    .mockResolvedValue(MADE);
  vi.mocked(apiClient.list)
    .mockResolvedValueOnce([])
    .mockResolvedValue([GUEST]);
  vi.mocked(apiClient.put).mockResolvedValue(null);
  await fileGuest105();

  expect(apiClient.put).toHaveBeenCalledExactlyOnceWith(
    "/api/v1/clusters/c1/vms/guest-01/folder",
    { folder_id: "f1" },
  );
  expect(said()).toEqual([]);
});

it.each<[string, () => void, string[], number]>([
  [
    "never shows up",
    () => {
      vi.mocked(apiClient.get).mockResolvedValue(MADE);
      vi.mocked(apiClient.list).mockResolvedValue([]);
    },
    [
      "warning: Guest 105 did not show up in time to be filed into folder01. Move it there from Discovered.",
    ],
    0,
  ],
  [
    "has a task this role cannot read",
    () => {
      vi.mocked(apiClient.get).mockRejectedValue(DENIED);
    },
    ["error: Filing guest 105 into folder01 failed: permission denied"],
    0,
  ],
  [
    "cannot be listed",
    () => {
      vi.mocked(apiClient.get).mockResolvedValue(MADE);
      vi.mocked(apiClient.list).mockRejectedValue(DENIED);
    },
    ["error: Filing guest 105 into folder01 failed: permission denied"],
    0,
  ],
  [
    "is refused",
    () => {
      vi.mocked(apiClient.get).mockResolvedValue(MADE);
      vi.mocked(apiClient.list).mockResolvedValue([GUEST]);
      vi.mocked(apiClient.put).mockRejectedValue(DENIED);
    },
    ["error: Filing linux01 into folder01 failed: permission denied"],
    1,
  ],
  [
    "was not made: the task's own news",
    () => {
      vi.mocked(apiClient.get).mockResolvedValue({
        status: "stopped",
        exit_status: "unable to create VM",
      });
      vi.mocked(apiClient.list).mockResolvedValue([GUEST]);
      vi.mocked(apiClient.put).mockResolvedValue(null);
    },
    [],
    0,
  ],
  [
    "outlives the session that made it",
    () => {
      vi.mocked(apiClient.get).mockImplementation(() => {
        clearTokens();
        return Promise.resolve(MADE);
      });
      vi.mocked(apiClient.list).mockResolvedValue([GUEST]);
      vi.mocked(apiClient.put).mockResolvedValue(null);
    },
    [],
    0,
  ],
])("when the guest %s", async (_case, serve, toasts, puts) => {
  serve();
  await fileGuest105();
  expect(said()).toEqual(toasts);
  expect(apiClient.put).toHaveBeenCalledTimes(puts);
});
