import { useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Camera, History, Loader2, Trash2 } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Panel } from "@/components/page/Panel";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime } from "@/lib/format";
import type { PortalMachineDetail, PortalSnapshot } from "@/types/api";
import {
  usePortalSnapshotChange,
  usePortalSnapshots,
} from "../api/portal-snapshots";
import { restoreIsOpen } from "../lib/machine-state";
import { TakeSnapshotDialog } from "./TakeSnapshotDialog";
import { TypedConfirmDialog } from "./TypedConfirmDialog";

function takenBy(s: PortalSnapshot, t: TFunction<"portal">): string {
  if (s.source === "provider") return t("snapshots.byProvider");
  if (s.taken_by === "you") return t("snapshots.byYou");
  if (s.taken_by === null) return t("snapshots.byFormer");
  return t("snapshots.byMember", { email: s.taken_by });
}

/** The machine's snapshots: take, roll back (typed), delete (portal-taken only). */
export function SnapshotsTab({ machine }: { machine: PortalMachineDetail }) {
  const { t } = useTranslation("portal");
  const { query, watch } = usePortalSnapshots(machine.id);
  const change = usePortalSnapshotChange(machine.id, () => {
    watch();
    toast.success(t("snapshots.requested"));
  });
  const [taking, setTaking] = useState(false);
  const [rollback, setRollback] = useState<string | null>(null);
  const [removing, setRemoving] = useState<PortalSnapshot | null>(null);

  if (query.isPending) return <Skeleton className="h-32 w-full" />;
  if (query.data === undefined) {
    return (
      <p role="alert" className="text-sm text-muted-foreground">
        {t("snapshots.loadFailed")}
      </p>
    );
  }
  const data = query.data;
  const canCreate = machine.permissions.includes("snapshot.create");
  // Staff hold the machine after a restore: the server refuses a rollback.
  const held = machine.restore?.attention === true;
  const readOnly =
    machine.suspended || !machine.available || restoreIsOpen(machine.restore);

  if (!data.supported) {
    return (
      <p className="text-sm text-muted-foreground">
        {t("snapshots.unsupported")}
      </p>
    );
  }

  return (
    <Panel
      title={t("snapshots.title")}
      aside={t("snapshots.used", { used: data.used, limit: data.limit })}
      actions={
        canCreate && (
          <Button
            size="sm"
            disabled={readOnly}
            onClick={() => {
              setTaking(true);
            }}
          >
            <Camera className="h-4 w-4" />
            {t("snapshots.take")}
          </Button>
        )
      }
    >
      {data.items.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("snapshots.empty")}</p>
      ) : (
        <ul className="divide-y">
          {data.items.map((s) => (
            <li
              key={s.name}
              className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="break-all font-mono text-sm">{s.name}</span>
                  {s.memory && (
                    <Badge variant="secondary">{t("snapshots.memory")}</Badge>
                  )}
                  {s.pending && (
                    <span className="flex items-center gap-1 text-xs text-muted-foreground">
                      <Loader2 className="h-3 w-3 animate-spin" />
                      {t("snapshots.pending")}
                    </span>
                  )}
                </div>
                <p className="break-words text-sm text-muted-foreground">
                  {s.description === ""
                    ? t("snapshots.noDescription")
                    : s.description}
                </p>
                <p className="text-xs text-muted-foreground">
                  {[
                    s.created_at === null ? null : formatDateTime(s.created_at),
                    takenBy(s, t),
                  ]
                    .filter((x) => x !== null)
                    .join(" · ")}
                </p>
              </div>
              <div className="flex shrink-0 gap-2">
                {s.can_rollback && !s.pending && (
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={readOnly || held || change.isPending}
                    onClick={() => {
                      setRollback(s.name);
                    }}
                  >
                    <History className="h-4 w-4" />
                    {t("snapshots.rollback")}
                  </Button>
                )}
                {s.can_delete && !s.pending && (
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={readOnly || change.isPending}
                    onClick={() => {
                      setRemoving(s);
                    }}
                  >
                    <Trash2 className="h-4 w-4" />
                    {t("snapshots.delete")}
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      <TakeSnapshotDialog
        open={taking}
        memoryOffered={data.memory_allowed && machine.kind === "vm"}
        busy={change.isPending}
        onClose={() => {
          setTaking(false);
        }}
        onTake={(description, memory) => {
          change.mutate({ kind: "create", description, memory });
          setTaking(false);
        }}
      />
      <TypedConfirmDialog
        name={rollback}
        title={t("snapshots.rollbackTitle")}
        description={t("snapshots.rollbackDescription")}
        confirmLabel={t("snapshots.rollbackConfirm")}
        cancelLabel={t("snapshots.cancel")}
        onClose={() => {
          setRollback(null);
        }}
        onConfirm={(name) => {
          change.mutate({ kind: "rollback", name });
        }}
      />
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(s) => {
          change.mutate({ kind: "delete", name: s.name });
        }}
        title={() => t("snapshots.deleteTitle")}
        description={() => t("snapshots.deleteDescription")}
        confirmLabel={t("snapshots.deleteConfirm")}
        cancelLabel={t("snapshots.cancel")}
      />
    </Panel>
  );
}
