import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Undo2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  isPVEVersionKnown,
  PVE_FEATURES,
  releaseMayHave,
} from "@/lib/pve-version";
import { useRevertSDN, useSDNPending } from "../api/network-queries";

/** What is typed to confirm; the dialog's own word, not an object's name. */
const CONFIRM_WORD = "revert";

/**
 * Revert, which Proxmox's own GUI does not offer: the API's rollback of the
 * pending SDN configuration (PVE 9.0). It undoes everyone's staged changes, so
 * it is held behind a typed word. Offered to a manager on a cluster that has it.
 */
export function SDNRevertDialog({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("networks");
  const [open, setOpen] = useState(false);
  const { data: cluster } = useCluster(clusterId);
  const revert = useRevertSDN(clusterId);
  const list = useSDNPending(clusterId, open);
  const staged = Object.entries(list.data?.pending ?? {}).flatMap(
    ([kind, items]) => items.map((i) => `${kind}: ${i.id} (${i.state})`),
  );
  const release = cluster?.pve_version ?? "";
  if (
    isPVEVersionKnown(release) &&
    !releaseMayHave(release, PVE_FEATURES.SDN_ROLLBACK_LOCK)
  ) {
    return null;
  }
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          setOpen(true);
        }}
      >
        <Undo2 className="h-4 w-4" />
        {t("sdnRevert.button")}
      </Button>
      <TypeToConfirmDialog
        target={open ? CONFIRM_WORD : null}
        onClose={() => {
          setOpen(false);
        }}
        name={(w) => w}
        title={() => t("sdnRevert.title")}
        description={() => t("sdnRevert.description")}
        details={() => (
          <div className="max-h-48 overflow-auto rounded border p-2 text-sm">
            {list.isError ? (
              t("sdnRevert.unreadable")
            ) : !list.data ? (
              t("sdnRevert.loading")
            ) : staged.length === 0 ? (
              t("sdnRevert.nothing")
            ) : (
              <ul className="space-y-0.5 font-mono">
                {staged.map((line) => (
                  <li key={line}>{line}</li>
                ))}
              </ul>
            )}
          </div>
        )}
        confirmLabel={t("sdnRevert.confirm")}
        canConfirm={list.data !== undefined}
        onConfirm={() => {
          // Only the list the dialog showed can be confirmed: its fingerprint.
          if (!list.data) return;
          revert.mutate(list.data.fingerprint, {
            onSuccess: () => {
              setOpen(false);
            },
          });
        }}
      />
    </>
  );
}
