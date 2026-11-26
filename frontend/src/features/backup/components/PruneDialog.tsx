import { useMemo, useRef, useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Scissors } from "lucide-react";
import { usePermissions } from "@/hooks/usePermissions";
import {
  usePBSServers,
  usePBSSnapshots,
  usePruneDatastore,
} from "../api/backup-queries";
import { NativeSelect } from "@/components/page/Field";
import type { PBSPruneResult } from "../types/backup";
import { DateTime } from "@/components/DateTime";

interface PruneDialogProps {
  pbsId: string;
  store: string;
  /**
   * The group to prune, from its row in the Snapshots tab: the dialog opens
   * with it, offers no other, and closes through onClose. Left out, the dialog
   * has its own Prune button and a group to pick.
   */
  group?: { ns: string; backup_type: string; backup_id: string } | undefined;
  onClose?: (() => void) | undefined;
}

function formatUnixTime(ts: number) {
  return <DateTime value={ts * 1000} />;
}

/** The six retention counts, in the order PBS applies them. */
const KEEP_FIELDS = [
  { id: "last", labelKey: "pruneDialog.keepLast" },
  { id: "hourly", labelKey: "pruneDialog.keepHourly" },
  { id: "daily", labelKey: "pruneDialog.keepDaily" },
  { id: "weekly", labelKey: "pruneDialog.keepWeekly" },
  { id: "monthly", labelKey: "pruneDialog.keepMonthly" },
  { id: "yearly", labelKey: "pruneDialog.keepYearly" },
] as const;

type KeepId = (typeof KEEP_FIELDS)[number]["id"];

/** Every count empty: PBS's default, which keeps everything. */
const NO_KEEP: Record<KeepId, string> = {
  last: "",
  hourly: "",
  daily: "",
  weekly: "",
  monthly: "",
  yearly: "",
};

const GROUP_SEPARATOR = "/";

/**
 * A group's option value: "<type>/<id>", after its namespace unless that is the
 * root. A group is one guest's snapshots in one namespace.
 */
function groupValue(ns: string, type: string, id: string): string {
  const group = `${type}${GROUP_SEPARATOR}${id}`;
  return ns === "" ? group : `${ns}${GROUP_SEPARATOR}${group}`;
}

/** What a preview was asked with; Remove sends this, never the live form. */
type PruneBody = {
  ns: string;
  backup_type: string;
  backup_id: string;
  dry_run: boolean;
  keep_last: number;
  keep_hourly: number;
  keep_daily: number;
  keep_weekly: number;
  keep_monthly: number;
  keep_yearly: number;
};

export function PruneDialog({
  pbsId,
  store,
  group: preset,
  onClose,
}: PruneDialogProps) {
  const { t } = useTranslation("backup");
  const presetValue =
    preset === undefined
      ? ""
      : groupValue(preset.ns, preset.backup_type, preset.backup_id);
  const [open, setOpen] = useState(preset !== undefined);
  // groupValue of the group to prune; "" until one is picked.
  const [group, setGroup] = useState(presetValue);
  const [keep, setKeep] = useState(NO_KEEP);
  const [preview, setPreview] = useState<{
    sent: PruneBody;
    results: PBSPruneResult[];
  } | null>(null);

  const pruneMutation = usePruneDatastore();
  const { data: snapshots } = usePBSSnapshots(pbsId, store, open);
  // A real prune takes delete:backup, a preview manage:backup (operator
  // decision 4), on the server's cluster or, for a standalone server,
  // install-wide (requirePBSPerm).
  const { hasPermission, hasGlobalPermission } = usePermissions();
  const server = usePBSServers(open).data?.find((s) => s.id === pbsId);
  const canRemove = (server?.cluster_id ? hasPermission : hasGlobalPermission)(
    "delete",
    "backup",
  );
  const groups = useMemo(() => {
    const counts = new Map<
      string,
      { ns: string; type: string; id: string; n: number }
    >();
    for (const snap of snapshots ?? []) {
      const key = groupValue(snap.ns, snap.backup_type, snap.backup_id);
      const entry = counts.get(key) ?? {
        ns: snap.ns,
        type: snap.backup_type,
        id: snap.backup_id,
        n: 0,
      };
      entry.n += 1;
      counts.set(key, entry);
    }
    return [...counts.entries()].sort(([a], [b]) => a.localeCompare(b));
  }, [snapshots]);

  const selected = groups.find(([key]) => key === group)?.[1];

  // The previewed values are the ones Remove sends, so any change to the group
  // or a count drops the preview rather than let Remove send what it never showed.
  const changeGroup = (value: string) => {
    setGroup(value);
    setPreview(null);
  };
  const changeKeep = (id: KeepId, value: string) => {
    setKeep((prev) => ({ ...prev, [id]: value }));
    setPreview(null);
  };

  const count = (id: KeepId) => Number(keep[id] === "" ? 0 : keep[id]);
  const body = (dryRun: boolean): PruneBody => ({
    ns: selected?.ns ?? "",
    backup_type: selected?.type ?? "",
    backup_id: selected?.id ?? "",
    dry_run: dryRun,
    keep_last: count("last"),
    keep_hourly: count("hourly"),
    keep_daily: count("daily"),
    keep_weekly: count("weekly"),
    keep_monthly: count("monthly"),
    keep_yearly: count("yearly"),
  });

  // The form as of the latest render, to drop a preview answered after the
  // form moved on.
  const liveForm = useRef("");
  liveForm.current = JSON.stringify(body(true));

  const resetForm = () => {
    setPreview(null);
    setGroup(presetValue);
    setKeep(NO_KEEP);
  };
  const close = () => {
    setOpen(false);
    resetForm();
    onClose?.();
  };

  const handlePreview = () => {
    const sent = body(true);
    pruneMutation.mutate(
      { pbsId, store, body: sent },
      {
        onSuccess: (results) => {
          if (JSON.stringify(sent) === liveForm.current) {
            setPreview({ sent, results });
          }
        },
      },
    );
  };

  const handleExecute = () => {
    if (!preview) return;
    pruneMutation.mutate(
      { pbsId, store, body: { ...preview.sent, dry_run: false } },
      {
        onSuccess: close,
      },
    );
  };

  const results = preview?.results;
  const toRemove = results?.filter((r) => !r.keep && !r.protected) ?? [];
  const toKeep = results?.filter((r) => r.keep || r.protected) ?? [];

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (v) setOpen(true);
        else close();
      }}
    >
      {preset === undefined && (
        <DialogTrigger asChild>
          <Button variant="outline" size="sm" className="gap-1.5">
            <Scissors className="h-3.5 w-3.5" />
            {t("pruneDialog.prune")}
          </Button>
        </DialogTrigger>
      )}
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("pruneDialog.title", { store })}</DialogTitle>
          <DialogDescription>{t("pruneDialog.description")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <div className="space-y-1.5">
            <Label htmlFor="prune-group" className="text-sm font-medium">
              {t("pruneDialog.group")}
            </Label>
            <NativeSelect
              id="prune-group"
              value={group}
              disabled={pruneMutation.isPending || preset !== undefined}
              onChange={(e) => {
                changeGroup(e.target.value);
              }}
            >
              <option value="">
                {groups.length === 0
                  ? t("pruneDialog.noGroups")
                  : t("pruneDialog.pickGroup")}
              </option>
              {groups.map(([key, g]) => (
                <option key={key} value={key}>
                  {g.ns === ""
                    ? t("pruneDialog.groupOption", {
                        type: g.type,
                        id: g.id,
                        count: g.n,
                      })
                    : t("pruneDialog.groupOptionInNamespace", {
                        type: g.type,
                        id: g.id,
                        // Not `ns`: i18next reads that as the key's namespace.
                        namespace: g.ns,
                        count: g.n,
                      })}
                </option>
              ))}
            </NativeSelect>
          </div>
          <fieldset>
            <legend className="pb-2 text-sm font-medium">
              {t("pruneDialog.keep")}
            </legend>
            <div className="grid grid-cols-[repeat(auto-fit,minmax(4.5rem,1fr))] gap-3">
              {KEEP_FIELDS.map((field) => (
                <div key={field.id} className="space-y-1">
                  <Label
                    htmlFor={`prune-${field.id}`}
                    className="text-xs text-muted-foreground"
                  >
                    {t(field.labelKey)}
                  </Label>
                  <Input
                    id={`prune-${field.id}`}
                    type="number"
                    min={0}
                    max={100000}
                    value={keep[field.id]}
                    disabled={pruneMutation.isPending}
                    onChange={(e) => {
                      changeKeep(field.id, e.target.value);
                    }}
                    className="h-8 text-sm"
                  />
                </div>
              ))}
            </div>
          </fieldset>

          {preview && (
            <div className="space-y-2">
              <p className="text-sm">
                <Trans
                  t={t}
                  i18nKey="pruneDialog.previewSummary"
                  values={{ remove: toRemove.length, kept: toKeep.length }}
                  components={{
                    remove: <span className="font-medium" />,
                    kept: <span className="text-muted-foreground" />,
                  }}
                />
              </p>
              <ul className="max-h-56 divide-y overflow-auto rounded-[7px] bg-foreground/[0.04] px-3">
                {preview.results.map((r) => (
                  <li
                    key={`${r["backup-type"]}-${r["backup-id"]}-${String(r["backup-time"])}`}
                    className="flex items-center justify-between gap-3 py-1.5 text-xs"
                  >
                    <span className="font-mono">
                      {r["backup-type"]}/{r["backup-id"]}{" "}
                      <span className="text-muted-foreground">
                        {formatUnixTime(r["backup-time"])}
                      </span>
                    </span>
                    {r.protected ? (
                      <span className="text-muted-foreground">
                        {t("pruneDialog.protected")}
                      </span>
                    ) : r.keep ? (
                      <span className="text-muted-foreground">
                        {t("pruneDialog.keepStatus")}
                      </span>
                    ) : (
                      <span className="font-medium text-red-700 dark:text-red-400">
                        {t("pruneDialog.removeStatus")}
                      </span>
                    )}
                  </li>
                ))}
              </ul>
              {!canRemove && (
                <p className="text-sm text-muted-foreground">
                  {t("pruneDialog.removeNeedsDelete")}
                </p>
              )}
            </div>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={close}>
            {t("common:cancel")}
          </Button>
          {!preview && (
            <Button
              onClick={handlePreview}
              disabled={pruneMutation.isPending || selected === undefined}
            >
              {pruneMutation.isPending
                ? t("common:loading")
                : t("pruneDialog.preview")}
            </Button>
          )}
          {preview && (
            <Button
              variant="destructive"
              onClick={handleExecute}
              disabled={
                pruneMutation.isPending || toRemove.length === 0 || !canRemove
              }
            >
              {pruneMutation.isPending
                ? t("pruneDialog.pruning")
                : t("pruneDialog.removeSnapshots", { n: toRemove.length })}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
