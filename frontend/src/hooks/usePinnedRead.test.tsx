import type { ReactNode } from "react";
import { QueryClientProvider, useQuery } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";

import { createAppQueryClient } from "@/test/app-query-client";
import { usePinnedRead } from "./usePinnedRead";

// The app keeps reads fresh for minutes, so an editor reopened soon after gets
// its data from the cache and nothing refetches it: it must ask, or no read
// lands to pin and the editor never opens.
it("pins a read fetched after mount when the cache holds a fresh one", async () => {
  const qc = createAppQueryClient();
  qc.setQueryData(["realm", "pve"], "cached");
  const queryFn = vi.fn().mockResolvedValue("fresh");
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={qc}>{children}</QueryClientProvider>
  );

  const { result } = renderHook(
    () => usePinnedRead(useQuery({ queryKey: ["realm", "pve"], queryFn })),
    { wrapper },
  );

  await waitFor(() => {
    expect(result.current.opened).toBe("fresh");
  });
  expect(queryFn).toHaveBeenCalledTimes(1);
});
