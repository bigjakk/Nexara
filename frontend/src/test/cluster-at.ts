import type { QueryClient } from "@tanstack/react-query";
import { makeCluster } from "./cluster.fixtures";
import { createTestQueryClient } from "./test-utils";

/** A query client already holding cluster c1 at `version`, so a dialog's
 *  version-dependent body does not wait on a fetch. */
export function clusterAt(version: string): QueryClient {
  const client = createTestQueryClient({ keepCache: true });
  client.setQueryData(
    ["clusters", "c1"],
    makeCluster({ pve_version: version }),
  );
  return client;
}
