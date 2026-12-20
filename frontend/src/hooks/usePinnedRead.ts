import { useEffect, useState } from "react";
import type { UseQueryResult } from "@tanstack/react-query";

/**
 * The read an editor is drawn from, and whose digest its save sends: the
 * first that lands after it mounted. A refetch never moves it; `reload` does
 * once it succeeds, and moves `generation`, which keys the form so it starts
 * over from that read.
 */
export function usePinnedRead<T>(query: UseQueryResult<T>) {
  const [opened, setOpened] = useState<T | null>(null);
  const [generation, setGeneration] = useState(0);
  const { isSuccess, isFetchedAfterMount, isFetching, data, refetch } = query;
  // Data the cache still counts as fresh is not refetched on mount, so no read
  // would ever land: ask for one. Only with data, so a disabled read is left be.
  useEffect(() => {
    if (opened === null && isSuccess && !isFetchedAfterMount && !isFetching) {
      // Without cancelling one already on its way (an editor that refetches itself).
      void refetch({ cancelRefetch: false });
    }
  }, [opened, isSuccess, isFetchedAfterMount, isFetching, refetch]);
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
