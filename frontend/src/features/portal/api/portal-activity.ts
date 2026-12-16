import { useInfiniteQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import type { PortalActivity } from "@/types/api";

/** Newest first; each page is asked for with the last one's `next_before`. */
export function usePortalActivity(id: string) {
  return useInfiniteQuery({
    queryKey: ["portal", "activity", id] as const,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      apiClient.get<PortalActivity>(
        apiPath`/api/v1/portal/machines/${id}/activity?${queryParams({ before: pageParam })}`,
      ),
    // A tab remounts often; the app default would show a 5-minute-old list.
    staleTime: 0,
    getNextPageParam: (last) => last.next_before ?? undefined,
  });
}
