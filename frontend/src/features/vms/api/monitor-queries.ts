import { useMutation } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** What POST …/vms/:id/monitor answers: the text the QEMU monitor printed. */
export interface MonitorAnswer {
  output: string;
}

/**
 * Run one QEMU monitor command. The tab prints a failure in its own
 * transcript, so the app's toast is off (errorsHandledLocally). gcTime 0: a
 * command can carry a password (set_password), and the mutation cache drops
 * the variables the moment nothing observes it.
 */
export function useMonitorCommand(clusterId: string, vmId: string) {
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: (command: string) =>
      apiClient.post<MonitorAnswer>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/monitor`,
        { command },
      ),
  });
}
