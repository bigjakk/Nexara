import { PBSHistoryTimeline } from "@/features/backup/components/PBSHistoryTab";

/** What was done to the server in Nexara, with its latest tasks above it. */
export function HistoryTab({ pbsId }: { pbsId: string }) {
  return <PBSHistoryTimeline pbsId={pbsId} />;
}
