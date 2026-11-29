import type { VeeamCluster } from "../types/backup";

/**
 * Whether a Veeam cluster row still needs an operator. An unmapped
 * earlier-mapping row that holds no backups does not: it is kept on purpose, as
 * the record that the old mapping was not set, which is what keeps newly found
 * clusters from being mapped automatically. Mapping it to silence a warning
 * would undo that.
 */
export function needsMapping(row: VeeamCluster): boolean {
  return (
    row.cluster_id === null && !(row.is_placeholder && row.object_count === 0)
  );
}
