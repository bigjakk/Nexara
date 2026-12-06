import { useState } from "react";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useClusterNodes } from "../../api/cluster-queries";
import { useNodeHosts, useSaveNodeHosts } from "../../api/node-system-queries";
import { hostsTouchMembers } from "../../lib/hosts-file";

/**
 * The node's /etc/hosts as Proxmox's Hosts view shows it: the text, Save and
 * Revert. The whole file is written back with the digest it was read with, so
 * an edit made elsewhere meanwhile is refused (409) instead of overwritten.
 * The draft and the digest it was started from outlive a re-read, so a refused
 * save keeps the operator's text and says why; Revert takes the new read.
 */
export function NodeHostsPanel({
  clusterId,
  nodeName,
  online,
  canEdit,
}: {
  clusterId: string;
  nodeName: string;
  online: boolean;
  canEdit: boolean;
}) {
  const query = useNodeHosts(clusterId, nodeName, online);
  return (
    <Panel
      title="Hosts file"
      aside="/etc/hosts. Keep this node's name resolving to its cluster address."
    >
      <div className="px-[18px] pb-4">
        {query.data === undefined ? (
          <QueryStateNotice
            query={query}
            subject="this node's hosts file"
            empty={null}
          />
        ) : (
          <HostsEditor
            key={nodeName}
            clusterId={clusterId}
            nodeName={nodeName}
            read={query.data}
            canEdit={canEdit && online}
          />
        )}
      </div>
    </Panel>
  );
}

function HostsEditor({
  clusterId,
  nodeName,
  read,
  canEdit,
}: {
  clusterId: string;
  nodeName: string;
  read: { data: string; digest: string };
  canEdit: boolean;
}) {
  // null until the operator types; baseDigest is the read the draft started from.
  const [draft, setDraft] = useState<{ text: string; base: string } | null>(
    null,
  );
  const [error, setError] = useState("");
  const save = useSaveNodeHosts(clusterId, nodeName);
  const settle = useSaveOutcome(`${clusterId}/${nodeName}`);
  const members = (useClusterNodes(clusterId).data ?? []).map((n) => n.name);
  const shown = draft?.text ?? read.data;
  const warn =
    draft !== null && hostsTouchMembers(read.data, draft.text, members);
  return (
    <div className="space-y-2.5">
      <Textarea
        aria-label="Hosts file"
        className="min-h-48 font-mono text-[12.5px]"
        spellCheck={false}
        readOnly={!canEdit}
        value={shown}
        onChange={(e) => {
          setDraft({ text: e.target.value, base: draft?.base ?? read.digest });
        }}
      />
      {warn && (
        <p className="text-sm text-amber-700 dark:text-amber-400">
          This edit changes a line that names a cluster node or a loopback
          address. It also needs manage:cluster, and a wrong address can cut the
          node off.
        </p>
      )}
      {error !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {canEdit && (
        <div className="flex gap-2">
          <Button
            size="sm"
            disabled={draft === null || save.isPending}
            onClick={() => {
              if (draft === null) return;
              setError("");
              settle(
                save.mutateAsync({ data: draft.text, digest: draft.base }),
                {
                  action: `Saving the hosts file of ${nodeName}`,
                  onSuccess: () => {
                    setDraft(null);
                  },
                  onError: (e) => {
                    setError(describeError(e) || "The save failed.");
                  },
                },
              );
            }}
          >
            Save
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={draft === null || save.isPending}
            onClick={() => {
              setDraft(null);
              setError("");
            }}
          >
            Revert
          </Button>
        </div>
      )}
    </div>
  );
}
