/** The schedule Proxmox runs a job on when it names none. */
export const DEFAULT_SCHEDULE = "*/15";

/**
 * The id Proxmox's Add window gives a job: the guest's highest job number
 * plus one (grid/Replication.js), so a gap left by a delete is not reused.
 */
export function nextJobId(
  guest: string,
  jobs: readonly { id: string }[],
): string {
  let highest = -1;
  for (const job of jobs) {
    const match = /^(\d+)-(\d+)$/.exec(job.id);
    if (match?.[1] === undefined || match[2] === undefined) continue;
    if (parseInt(match[1], 10) !== parseInt(guest, 10)) continue;
    highest = Math.max(highest, parseInt(match[2], 10));
  }
  return `${guest}-${String(highest + 1)}`;
}
