import { useEffect, useState } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type {
  PBSJobRead,
  PBSVerifyJobConfig,
  VerifyJobChange,
  VerifyJobCreate,
} from "../types/pbs-jobs";

/**
 * One verify job, read live from PBS, again as its editor opens: the digest
 * its save sends is that read's.
 */
export function usePBSVerifyJob(pbsId: string, jobId: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "verify-jobs", jobId, "config"],
    queryFn: () =>
      apiClient.get<PBSJobRead<PBSVerifyJobConfig>>(
        apiPath`/api/v1/pbs-servers/${pbsId}/verify-jobs/${jobId}`,
      ),
    enabled: pbsId.length > 0 && jobId.length > 0,
    staleTime: 0,
  });
}

/**
 * The read an editor is drawn from, and whose digest its save sends: the
 * first that lands after it mounted. A refetch never moves it; `reload` does
 * once it succeeds, and moves `generation`, which keys the form so it starts
 * over from that read.
 */
export function usePinnedRead<T>(query: UseQueryResult<T>) {
  const [opened, setOpened] = useState<T | null>(null);
  const [generation, setGeneration] = useState(0);
  const { isSuccess, isFetchedAfterMount, isFetching, data } = query;
  useEffect(() => {
    if (opened === null && isSuccess && isFetchedAfterMount && !isFetching) {
      setOpened(data);
    }
  }, [opened, isSuccess, isFetchedAfterMount, isFetching, data]);
  const reload = async (): Promise<boolean> => {
    const res = await query.refetch();
    if (!res.isSuccess) return false;
    setOpened(res.data);
    setGeneration((g) => g + 1);
    return true;
  };
  return { opened, generation, reload };
}

/** Add a verify job. Its dialog shows a failure itself and settles it through useSaveOutcome. */
export function useCreateVerifyJob() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ pbsId, body }: { pbsId: string; body: VerifyJobCreate }) =>
      apiClient.post<{ status: string; id: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/verify-jobs`,
        body,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "verify-jobs"],
      });
    },
  });
}

/** Change a verify job, as useCreateVerifyJob adds one. */
export function useUpdateVerifyJob() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      jobId,
      change,
    }: {
      pbsId: string;
      jobId: string;
      change: VerifyJobChange;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/verify-jobs/${jobId}`,
        change,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "verify-jobs"],
      });
    },
  });
}

/** Remove a verify job, as PBS's Remove does: without a digest. A failure is the app's toast. */
export function useDeleteVerifyJob() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ pbsId, jobId }: { pbsId: string; jobId: string }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/verify-jobs/${jobId}`,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "verify-jobs"],
      });
    },
  });
}
