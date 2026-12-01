import type { VeeamCluster } from "../types/backup";

/**
 * Whether a Veeam cluster row still needs an operator. Two unmapped rows do
 * not: one an operator marked as not managed here, and an earlier-mapping row
 * that holds no backups, which is kept on purpose as the record that the old
 * mapping was not set: that is what keeps newly found clusters from being
 * mapped automatically, and mapping it to silence a warning would undo it.
 */
export function needsMapping(row: VeeamCluster): boolean {
  return (
    row.cluster_id === null &&
    !row.not_managed &&
    !(row.is_placeholder && row.object_count === 0)
  );
}
