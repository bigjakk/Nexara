import { expect, it, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { createWrapper } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "./pbs-version";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A field is offered from its floor's patch level on, and while the version is
// not known, since PBS itself refuses a key it does not know.
it.each([
  ["4.0.20", PBS_FEATURES.VERIFY_JOB_THREADS, true],
  ["4.0.19", PBS_FEATURES.VERIFY_JOB_THREADS, false],
  ["4.1.6", PBS_FEATURES.VERIFY_JOB_THREADS, true],
  ["4.0.22", PBS_FEATURES.VERIFY_THREADS, true],
  ["2.1.6", PBS_FEATURES.NAMESPACES, false],
  ["", PBS_FEATURES.MOVE, true],
])("pbsOffers(%j, %j) is %s", (version, floor, want) => {
  expect(pbsOffers(version, floor)).toBe(want);
});

// node-status is view:backup's; a role with view:pbs alone is refused it and
// reads the version from the probe, or the journal is offered on a server too old.
it("reads the version from the probe when node-status is refused", async () => {
  grantPermissions("view:pbs");
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    path.endsWith("/permissions")
      ? Promise.resolve({ version: "4.1.2" })
      : Promise.reject(new Error("403")),
  );
  const { result } = renderHook(() => usePBSVersion("p1"), {
    wrapper: createWrapper(),
  });
  await waitFor(() => {
    expect(result.current).toBe("4.1.2");
  });
});
