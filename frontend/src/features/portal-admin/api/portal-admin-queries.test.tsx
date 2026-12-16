import { afterEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import { toast } from "sonner";
import { clearTokens, storeTokens } from "@/lib/api-client";
import { VIEWER, authResponse } from "@/test/fake-server";
import { createWrapper } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import { useConfirmGuestIdentity } from "./portal-admin-queries";

vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const CONFIRM =
  "POST /api/v1/clusters/cluster-1/guests/100/portal/confirm-identity";
const expected = {
  expected_uid: "u",
  expected_created_at: "2026-12-10T00:00:00Z",
};

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

// A failure that arrives after the session ended is nobody's toast.
describe("useConfirmGuestIdentity", () => {
  it.each([
    ["in the session that asked", false, 1],
    ["after that session ended", true, 0],
  ])("reports a failure %s", async (_name, endSession, toasts) => {
    storeTokens(authResponse(VIEWER)); // a signed-in session, so the request needs no refresh
    stubApi(
      {},
      {
        [CONFIRM]: () => {
          if (endSession) clearTokens();
          return new Response(
            JSON.stringify({ error: "identity_changed", message: "x" }),
            {
              status: 409,
              headers: { "Content-Type": "application/json" },
            },
          );
        },
      },
    );
    const { result } = renderHook(
      () => useConfirmGuestIdentity("cluster-1", 100),
      {
        wrapper: createWrapper({ router: false }),
      },
    );
    await act(async () => {
      await result.current.mutateAsync(expected).catch(() => undefined);
    });
    expect(vi.mocked(toast.error)).toHaveBeenCalledTimes(toasts);
  });
});
