import { useState } from "react";
import { useTranslation } from "react-i18next";
import { MoreHorizontal, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { usePermissions } from "@/hooks/usePermissions";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { formatExactDateTime } from "@/lib/format";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import {
  useBackupArchiveConfig,
  useBackupArchiveNotes,
  useDeleteBackupArchive,
  useSetBackupArchiveProtected,
  useUpdateBackupArchiveNotes,
} from "../api/backup-queries";
import { archivePlace } from "../lib/backup-places";
import type { BackupArchiveRef, PVEBackupArchive } from "../types/backup";
import { NotesDialog } from "./NotesDialog";
import { FileRestoreDialog } from "./FileRestoreDialog";
import { RestoreDialog } from "./RestoreDialog";

function refOf(a: PVEBackupArchive): BackupArchiveRef {
  return { clusterId: a.cluster_id, volid: a.volid, node: a.node };
}

interface ArchiveRowActionsProps {
  archive: PVEBackupArchive;
  /**
   * Whether the archive's storage was read at its last listing. The server
   * acts only on what it could list again, so the row is read-only otherwise.
   */
  readable: boolean;
  /** Where a restore goes unless the user picks elsewhere: the guest's node. */
  defaultNode?: string | undefined;
}

/**
 * Restore, delete, edit the note of, and protect an archive Proxmox VE lists,
 * each as the caller's grants allow: manage:backup for all but the delete,
 * which takes delete:backup.
 */
export function ArchiveRowActions({
  archive,
  readable,
  defaultNode,
}: ArchiveRowActionsProps) {
  const { t } = useTranslation("backup");
  const { hasPermission } = usePermissions();
  const canManage = hasPermission("manage", "backup");
  const canDelete = hasPermission("delete", "backup");
  // A backup's configuration is its guest's: the server asks view on the
  // guest's kind, and on both for a backup of no known kind.
  const canShowConfig = (
    archive.guest_type === "qemu"
      ? ["vm"]
      : archive.guest_type === "lxc"
        ? ["container"]
        : ["vm", "container"]
  ).every((kind) => hasPermission("view", kind));
  const [deleting, setDeleting] = useState<PVEBackupArchive | null>(null);
  const [editingNotes, setEditingNotes] = useState(false);
  const [showingConfig, setShowingConfig] = useState(false);
  const [browsing, setBrowsing] = useState(false);
  const protect = useSetBackupArchiveProtected();
  const remove = useDeleteBackupArchive();

  // Proxmox's file restore reads a PBS backup only; the server asks manage:backup
  // and view on the guest's kind, as it does for the configuration.
  const canBrowse =
    canManage && canShowConfig && archive.format.startsWith("pbs-");
  if (!canManage && !canDelete && !canShowConfig) return null;
  if (!readable) {
    return (
      <span
        className="text-xs text-muted-foreground"
        title={t("pveArchiveReadOnlyHint")}
      >
        {t("pveArchiveReadOnly")}
      </span>
    );
  }

  return (
    <div className="flex items-center justify-end gap-1">
      {/* An archive of no known kind has nothing to restore it as. */}
      {canManage && archive.guest_type !== "" && (
        <RestoreDialog archive={archive} defaultNode={defaultNode} />
      )}
      {canDelete && (
        // The hint is the wrapper's: a disabled button takes no pointer events.
        <span
          className="inline-flex"
          title={archive.protected ? t("pveArchiveDeleteProtected") : undefined}
        >
          <Button
            variant="ghost"
            size="sm"
            className="h-7 w-7 p-0 text-muted-foreground hover:text-destructive"
            title={
              archive.protected
                ? t("pveArchiveDeleteProtected")
                : t("pveArchiveDelete")
            }
            aria-label={t("pveArchiveDelete")}
            disabled={archive.protected}
            onClick={() => {
              setDeleting(archive);
            }}
          >
            <Trash2 className="h-4 w-4" />
          </Button>
        </span>
      )}
      {(canManage || canShowConfig) && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="sm"
              className="h-7 w-7 p-0 text-muted-foreground"
              aria-label={t("pveArchiveMore")}
              title={t("pveArchiveMore")}
            >
              <MoreHorizontal className="h-4 w-4" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            {canShowConfig && (
              <DropdownMenuItem
                onSelect={() => {
                  setShowingConfig(true);
                }}
              >
                {t("pveArchiveShowConfig")}
              </DropdownMenuItem>
            )}
            {canBrowse && (
              <DropdownMenuItem
                onSelect={() => {
                  setBrowsing(true);
                }}
              >
                {t("pveArchiveFileRestore")}
              </DropdownMenuItem>
            )}
            {canManage && (
              <DropdownMenuItem
                onSelect={() => {
                  setEditingNotes(true);
                }}
              >
                {t("pveArchiveEditNotes")}
              </DropdownMenuItem>
            )}
            {canManage && (
              <DropdownMenuItem
                disabled={protect.isPending}
                onSelect={() => {
                  protect.mutate({
                    ref: refOf(archive),
                    protected: !archive.protected,
                  });
                }}
              >
                {archive.protected
                  ? t("pveArchiveUnprotect")
                  : t("pveArchiveProtect")}
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      <ConfirmDeleteDialog
        target={deleting}
        onClose={() => {
          setDeleting(null);
        }}
        onConfirm={(a) => {
          remove.mutate(refOf(a));
        }}
        title={() => t("pveArchiveDeleteTitle")}
        description={(a) =>
          t("pveArchiveDeleteDescription", {
            time: formatExactDateTime(a.ctime * 1000),
            place: archivePlace(a),
          })
        }
      />
      {showingConfig && (
        <ArchiveConfigDialog
          archive={archive}
          onClose={() => {
            setShowingConfig(false);
          }}
        />
      )}
      {browsing && (
        <FileRestoreDialog
          source={{ kind: "archive", ...refOf(archive) }}
          name={archive.volid.split("/").pop() ?? archive.volid}
          isVM={archive.format === "pbs-vm"}
          onClose={() => {
            setBrowsing(false);
          }}
        />
      )}
      {editingNotes && (
        <ArchiveNotesDialog
          archive={archive}
          onClose={() => {
            setEditingNotes(false);
          }}
        />
      )}
    </div>
  );
}

/** The guest configuration a backup holds, read-only. */
function ArchiveConfigDialog({
  archive,
  onClose,
}: {
  archive: PVEBackupArchive;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const config = useBackupArchiveConfig(refOf(archive));
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("pveArchiveConfigTitle")}</DialogTitle>
          <DialogDescription>
            {t("pveArchiveConfigDescription", {
              file: archive.volid.split("/").pop() ?? archive.volid,
            })}
          </DialogDescription>
        </DialogHeader>
        {config.isLoading ? (
          <Skeleton className="h-40 w-full" />
        ) : config.isError ? (
          <p role="alert" className="text-sm text-destructive">
            {describeError(config.error)}
          </p>
        ) : (
          <pre className="max-h-[60vh] overflow-auto whitespace-pre rounded-md bg-muted p-3 font-mono text-xs">
            {config.data?.config}
          </pre>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** Edits an archive's whole note, read from Proxmox when it opens. */
function ArchiveNotesDialog({
  archive,
  onClose,
}: {
  archive: PVEBackupArchive;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const ref = refOf(archive);
  const notes = useBackupArchiveNotes(ref);
  const saveMutation = useUpdateBackupArchiveNotes();
  const settle = useSaveOutcome(`${ref.clusterId}/${ref.node}/${ref.volid}`);
  const loaded =
    typeof notes.data?.notes === "string" ? notes.data.notes : undefined;
  const loadError = notes.isError
    ? describeError(notes.error)
    : notes.data !== undefined && loaded === undefined
      ? t("pveArchiveNotesUnreadable")
      : null;

  return (
    <NotesDialog
      title={t("pveArchiveNotesTitle")}
      description={t("pveArchiveNotesDescription", {
        time: formatExactDateTime(archive.ctime * 1000),
      })}
      notes={loaded}
      loadError={loadError}
      saving={saveMutation.isPending}
      saveError={saveMutation.error?.message ?? null}
      onSave={(value) => {
        settle(saveMutation.mutateAsync({ ref, notes: value }), {
          action: t("pveArchiveNotesSaving", {
            file: archive.volid.split("/").pop() ?? archive.volid,
          }),
          onSuccess: onClose,
          onError: () => undefined, // shown in the dialog from the mutation's state
        });
      }}
      onClose={onClose}
    />
  );
}
