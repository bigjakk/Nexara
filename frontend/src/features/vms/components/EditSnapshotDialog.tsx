import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { Field } from "@/components/page/Field";
import { DateTime } from "@/components/DateTime";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useSetSnapshotDescription,
  useSnapshotConfig,
  type SnapshotConfig,
} from "../api/snapshot-config-queries";
import type { ResourceKind, Snapshot } from "../types/vm";

interface EditSnapshotDialogProps {
  /** The snapshot to edit; null while the dialog is closed. */
  snapshot: Snapshot | null;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  /** Whether the user may change the description (execute on the guest). */
  canEdit: boolean;
}

/** Proxmox's grid lists the snapshot's own keys but these two, sorted. */
const SHOWN_ELSEWHERE = new Set(["description", "snaptime"]);

function settingsOf(config: SnapshotConfig): [string, string][] {
  return Object.entries(config)
    .filter(([key]) => !SHOWN_ELSEWHERE.has(key))
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, value]): [string, string] => [
      key,
      typeof value === "string" ? value : JSON.stringify(value),
    ]);
}

/** Proxmox's Snapshots → Edit window: name, time, description and settings. */
export function EditSnapshotDialog(props: EditSnapshotDialogProps) {
  // Keyed on the snapshot, so each one opens with its own draft.
  return (
    <EditSnapshotBody
      key={props.snapshot?.name ?? ""}
      {...props}
      onClose={() => {
        props.onOpenChange(false);
      }}
    />
  );
}

function EditSnapshotBody({
  snapshot,
  onOpenChange,
  onClose,
  clusterId,
  resourceId,
  kind,
  canEdit,
}: EditSnapshotDialogProps & { onClose: () => void }) {
  const { t } = useTranslation("vms");
  const open = snapshot !== null;
  const name = snapshot?.name ?? "";
  const settle = useSaveOutcome(open ? name : null);
  const save = useSetSnapshotDescription();
  const config = useSnapshotConfig(clusterId, resourceId, kind, name, open);
  const [draft, setDraft] = useState<string | null>(null);

  // The description Proxmox holds now, else the list's.
  const stored =
    typeof config.data?.["description"] === "string"
      ? config.data["description"]
      : (snapshot?.description ?? "");
  const description = draft ?? stored;
  const changed = draft !== null && draft !== stored;
  const settings = config.data ? settingsOf(config.data) : [];

  function handleSubmit(e: React.SyntheticEvent) {
    e.preventDefault();
    if (!changed) return;
    // Only a changed description is sent.
    settle(
      save.mutateAsync({
        clusterId,
        resourceId,
        kind,
        snapName: name,
        description,
      }),
      {
        action: t("snapshotPanel.editing", { name }),
        onSuccess: onClose,
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) save.reset();
        onOpenChange(next);
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("snapshotPanel.editTitle", { name })}</DialogTitle>
          <DialogDescription>
            {snapshot?.snap_time !== undefined ? (
              <DateTime value={snapshot.snap_time * 1000} fallback="--" />
            ) : null}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="space-y-4">
          <Field label={t("snapshotPanel.description")} htmlFor="snapshot-edit">
            <Textarea
              id="snapshot-edit"
              value={description}
              disabled={!canEdit}
              onChange={(e) => {
                setDraft(e.target.value);
              }}
            />
          </Field>
          <Field label={t("snapshotPanel.settings")}>
            {config.isLoading ? (
              <p className="text-sm text-muted-foreground">
                {t("snapshotPanel.loading")}
              </p>
            ) : config.isError ? (
              <p className="text-sm text-destructive">{config.error.message}</p>
            ) : (
              <dl className="max-h-56 overflow-y-auto rounded-md border px-3 py-2 text-[12.5px]">
                {settings.map(([key, value]) => (
                  <div key={key} className="flex gap-3 py-0.5">
                    <dt className="w-32 shrink-0 font-medium">{key}</dt>
                    <dd className="min-w-0 break-words text-muted-foreground">
                      {value}
                    </dd>
                  </div>
                ))}
              </dl>
            )}
          </Field>
          {save.isError && (
            <p className="text-sm text-destructive">{save.error.message}</p>
          )}
          <DialogFooter className="gap-2 sm:gap-0">
            <Button type="button" variant="outline" onClick={onClose}>
              {canEdit ? t("snapshotPanel.cancel") : t("snapshotPanel.close")}
            </Button>
            {canEdit && (
              <Button type="submit" disabled={!changed || save.isPending}>
                {save.isPending
                  ? t("snapshotPanel.saving")
                  : t("snapshotPanel.save")}
              </Button>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
