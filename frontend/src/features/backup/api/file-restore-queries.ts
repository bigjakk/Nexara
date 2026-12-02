import { useQuery } from "@tanstack/react-query";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import type { SnapshotIdentityRef } from "../types/backup";

/** One file or directory of a backup, as Proxmox's file restore lists it. */
export interface FileRestoreEntry {
  /** The path in base64: what the next list and a download take. */
  filepath: string;
  /** Proxmox's pxar type letter: d, f, h, l, … */
  type: string;
  text: string;
  leaf: boolean;
  size?: number;
  mtime?: number;
}

/** The backup whose files are browsed: an archive Proxmox lists, or a PBS snapshot. */
export type FileRestoreSource =
  | { kind: "archive"; clusterId: string; volid: string; node: string }
  | { kind: "snapshot"; ref: SnapshotIdentityRef };

/** Proxmox's window reloads a directory up to 10 times on a 503, the restore VM starting. */
const STARTING_RETRIES = 10;
const STARTING_RETRY_MS = 1000;

/**
 * One directory of a backup ("/" for the top, else an entry's base64 filepath),
 * read live. A backup does not change, so it is read once.
 */
export function useFileRestoreList(
  source: FileRestoreSource,
  filepath: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["file-restore", source, filepath],
    queryFn: () =>
      apiClient.list<FileRestoreEntry>(
        source.kind === "archive"
          ? apiPath`/api/v1/clusters/${source.clusterId}/backup-archives/file-restore?${queryParams(
              {
                volid: source.volid,
                node: source.node,
                filepath,
              },
            )}`
          : apiPath`/api/v1/clusters/${source.ref.clusterId}/pbs-snapshots/file-restore?${queryParams(
              {
                pbs_server_id: source.ref.pbsServerId,
                datastore: source.ref.datastore,
                ns: source.ref.ns === "" ? undefined : source.ref.ns,
                backup_type: source.ref.backupType,
                backup_id: source.ref.backupId,
                backup_time: source.ref.backupTime,
                target_node: source.ref.targetNode,
                filepath,
              },
            )}`,
      ),
    enabled,
    staleTime: Infinity,
    retry: (failures, error) =>
      error instanceof ApiClientError &&
      error.status === 503 &&
      failures < STARTING_RETRIES,
    retryDelay: STARTING_RETRY_MS,
  });
}
