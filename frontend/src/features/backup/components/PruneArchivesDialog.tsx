import { useRef, useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Scissors } from "lucide-react";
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
import { NativeSelect } from "@/components/page/Field";
import { DateTime } from "@/components/DateTime";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { usePreviewPrune, usePruneBackups } from "../api/backup-queries";
import { archivePlace } from "../lib/backup-places";
import type {
  PVEBackupArchive,
  PruneMark,
  PruneRequest,
} from "../types/backup";
import { NotesNameAnother } from "./NotesNameAnother";

/** The six retention counts, in the order Proxmox applies them. */
const KEEP_FIELDS = [
  { id: "last", labelKey: "pruneDialog.keepLast" },
  { id: "hourly", labelKey: "pruneDialog.keepHourly" },
  { id: "daily", labelKey: "pruneDialog.keepDaily" },
  { id: "weekly", labelKey: "pruneDialog.keepWeekly" },
  { id: "monthly", labelKey: "pruneDialog.keepMonthly" },
  { id: "yearly", labelKey: "pruneDialog.keepYearly" },
] as const;

type KeepId = (typeof KEEP_FIELDS)[number]["id"];

const NO_KEEP: Record<KeepId, string> = {
  last: "",
  hourly: "",
  daily: "",
  weekly: "",
  monthly: "",
  yearly: "",
};

/** A storage that holds the guest's archives and was read at its last listing. */
export interface PrunePlace {
  storage: string;
  /** "" for a shared storage. */
  node: string;
}

const placeKey = (p: PrunePlace) => `${p.storage}/${p.node}`;

interface PruneArchivesDialogProps {
  clusterId: string;
  vmid: number;
  kind: "vm" | "ct";
  guestName: string;
  places: PrunePlace[];
  /** The archives the panel lists, to name each one the preview shows. */
  archives: PVEBackupArchive[];
  /** Names that are not a guest's, for the notes flag (NotesNameAnother). */
  notGuests: readonly (string | null | undefined)[];
}

/**
 * Prunes the archives under one VMID on one of its storages, by the
 * storage's own retention or counts given here. Proxmox groups backups by
 * VMID alone, so an earlier guest's archives under it are pruned too: each
 * row of the preview shows its notes, flagged when they name another guest.
 * A preview comes first, and Remove sends what it previewed, which the server
 * checks again just before it prunes; any change to the form drops it.
 */
export function PruneArchivesDialog({
  clusterId,
  vmid,
  kind,
  guestName,
  places,
  archives,
  notGuests,
}: PruneArchivesDialogProps) {
  const { t } = useTranslation("backup");
  const [open, setOpen] = useState(false);
  const [chosen, setChosen] = useState("");
  const [custom, setCustom] = useState(false);
  const [keep, setKeep] = useState(NO_KEEP);
  const [preview, setPreview] = useState<{
    sent: PruneRequest;
    marks: PruneMark[];
  } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const previewMutation = usePreviewPrune();
  const pruneMutation = usePruneBackups();
  const settle = useSaveOutcome(open);
  const pending = previewMutation.isPending || pruneMutation.isPending;

  const place =
    places.find((p) => placeKey(p) === chosen) ??
    (places.length === 1 ? places[0] : undefined);

  const request = (): PruneRequest | null => {
    if (!place) return null;
    const req: PruneRequest = {
      storage: place.storage,
      node: place.node,
      vmid,
      type: kind === "ct" ? "lxc" : "qemu",
    };
    if (custom) {
      for (const field of KEEP_FIELDS) {
        req[`keep_${field.id}`] = Number(keep[field.id] || 0);
      }
    }
    return req;
  };

  // The form as of the latest render, so a preview answered after the form
  // moved on is dropped rather than shown for the wrong request.
  const liveForm = useRef("");
  liveForm.current = JSON.stringify(request());

  const changed = () => {
    setPreview(null);
    setError(null);
  };
  const reset = () => {
    setChosen("");
    setCustom(false);
    setKeep(NO_KEEP);
    changed();
  };

  const handlePreview = () => {
    const sent = request();
    if (!sent) return;
    setError(null);
    settle(previewMutation.mutateAsync({ clusterId, req: sent }), {
      action: t("pruneArchivesPreviewAction", { guest: guestName }),
      onSuccess: (marks) => {
        if (JSON.stringify(sent) === liveForm.current) {
          setPreview({ sent, marks });
        }
      },
      onError: (err) => {
        setError(describeError(err));
      },
    });
  };

  // The preview only while the form still asks for what it previewed: a
  // change of the storages offered moves the form too.
  const shown =
    preview && JSON.stringify(preview.sent) === liveForm.current
      ? preview
      : null;
  const marks = shown?.marks ?? [];
  const toRemove = marks.filter((m) => m.mark === "remove");
  const notesOf = new Map(archives.map((a) => [a.volid, a.notes]));

  const handlePrune = () => {
    if (!shown) return;
    setError(null);
    const req = {
      ...shown.sent,
      expect_remove: toRemove.map((m) => m.volid),
    };
    settle(pruneMutation.mutateAsync({ clusterId, req }), {
      action: t("pruneArchivesAction", {
        guest: guestName,
        place: archivePlace(shown.sent),
      }),
      onSuccess: () => {
        setOpen(false);
        reset();
      },
      onError: (err) => {
        // A prune that no longer matches its preview is previewed again.
        setPreview(null);
        setError(describeError(err));
      },
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        setOpen(v);
        if (!v) reset();
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm" className="gap-1.5">
          <Scissors className="h-3.5 w-3.5" aria-hidden="true" />
          {t("pruneDialog.prune")}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {t("pruneArchivesTitle", { vmid, guest: guestName })}
          </DialogTitle>
          <DialogDescription>{t("pruneArchivesDescription")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <div className="space-y-1.5">
            <Label htmlFor="prune-archives-storage" className="text-sm">
              {t("pruneArchivesStorage")}
            </Label>
            <NativeSelect
              id="prune-archives-storage"
              value={place ? placeKey(place) : ""}
              disabled={pending}
              onChange={(e) => {
                setChosen(e.target.value);
                changed();
              }}
            >
              {places.length !== 1 && (
                <option value="">{t("pruneArchivesPickStorage")}</option>
              )}
              {places.map((p) => (
                <option key={placeKey(p)} value={placeKey(p)}>
                  {archivePlace(p)}
                </option>
              ))}
            </NativeSelect>
          </div>
          <fieldset className="space-y-2">
            <legend className="pb-1 text-sm font-medium">
              {t("pruneDialog.keep")}
            </legend>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="radio"
                name="prune-archives-retention"
                checked={!custom}
                disabled={pending}
                onChange={() => {
                  setCustom(false);
                  changed();
                }}
              />
              {t("pruneArchivesStorageRetention")}
            </label>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="radio"
                name="prune-archives-retention"
                checked={custom}
                disabled={pending}
                onChange={() => {
                  setCustom(true);
                  changed();
                }}
              />
              {t("pruneArchivesCustom")}
            </label>
            {custom && (
              <div className="grid grid-cols-[repeat(auto-fit,minmax(4.5rem,1fr))] gap-3 pt-1">
                {KEEP_FIELDS.map((field) => (
                  <div key={field.id} className="space-y-1">
                    <Label
                      htmlFor={`prune-archives-${field.id}`}
                      className="text-xs text-muted-foreground"
                    >
                      {t(field.labelKey)}
                    </Label>
                    <Input
                      id={`prune-archives-${field.id}`}
                      type="number"
                      min={0}
                      max={100000}
                      value={keep[field.id]}
                      disabled={pending}
                      onChange={(e) => {
                        setKeep((prev) => ({
                          ...prev,
                          [field.id]: e.target.value,
                        }));
                        changed();
                      }}
                      className="h-8 text-sm"
                    />
                  </div>
                ))}
              </div>
            )}
          </fieldset>

          {shown && (
            <div className="space-y-2">
              <p className="text-sm">
                <Trans
                  t={t}
                  i18nKey="pruneDialog.previewSummary"
                  values={{
                    remove: toRemove.length,
                    kept: marks.length - toRemove.length,
                  }}
                  components={{
                    remove: <span className="font-medium" />,
                    kept: <span className="text-muted-foreground" />,
                  }}
                />
              </p>
              <ul className="max-h-56 divide-y overflow-auto rounded-[7px] bg-foreground/[0.04] px-3">
                {marks.map((m) => (
                  <li
                    key={m.volid}
                    className="flex items-center justify-between gap-3 py-1.5 text-xs"
                  >
                    <span className="min-w-0">
                      <DateTime value={m.ctime * 1000} />
                      {notesOf.get(m.volid) && (
                        <span className="ml-2 text-muted-foreground">
                          {notesOf.get(m.volid)}
                        </span>
                      )}
                      <NotesNameAnother
                        notes={notesOf.get(m.volid) ?? ""}
                        guestName={guestName}
                        notGuests={notGuests}
                      />
                    </span>
                    {m.mark === "remove" ? (
                      <span className="font-medium text-red-700 dark:text-red-400">
                        {t("pruneDialog.removeStatus")}
                      </span>
                    ) : (
                      <span className="text-muted-foreground">
                        {m.mark === "keep"
                          ? t("pruneDialog.keepStatus")
                          : m.mark === "protected"
                            ? t("pruneDialog.protected")
                            : t("pruneArchivesRenamed")}
                      </span>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              setOpen(false);
              reset();
            }}
          >
            {t("common:cancel")}
          </Button>
          {shown ? (
            <Button
              variant="destructive"
              onClick={handlePrune}
              disabled={pending || toRemove.length === 0}
            >
              {pruneMutation.isPending
                ? t("pruneDialog.pruning")
                : t("pruneArchivesRemove", { count: toRemove.length })}
            </Button>
          ) : (
            <Button onClick={handlePreview} disabled={pending || !place}>
              {previewMutation.isPending
                ? t("common:loading")
                : t("pruneDialog.preview")}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
