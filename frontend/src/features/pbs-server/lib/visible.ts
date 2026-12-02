import { PBS_FEATURES, pbsOffers } from "@/features/backup/lib/pbs-version";
import type { PBSServerCan } from "../hooks/usePBSServerCan";

/** The entries of a block-shared table the caller may see on this server, by `order`. */
export function visibleEntries<
  T extends {
    order: number;
    can: (c: PBSServerCan) => boolean;
    minVersion?: keyof typeof PBS_FEATURES;
  },
>(entries: readonly T[], can: PBSServerCan, version: string): T[] {
  return entries
    .filter(
      (entry) =>
        entry.can(can) &&
        (entry.minVersion === undefined ||
          pbsOffers(version, PBS_FEATURES[entry.minVersion])),
    )
    .sort((a, b) => a.order - b.order);
}
