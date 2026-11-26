import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { FolderInput, FolderMinus, FolderPlus } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { CheckField, Field } from "@/components/page/Field";
import { TypeToConfirmDialog } from "@/components/TypeToConfirmDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { checkInteger } from "@/lib/field-checks";
import {
  useCreateNamespace,
  useDeleteNamespace,
  useMoveNamespace,
  type MoveNamespaceRequest,
} from "../api/pbs-namespace-queries";
import { maxDepthLimit, nsName, nsParent } from "../lib/pbs-namespace";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";
import { PBSTaskDialog } from "./PBSTaskDialog";

// A namespace's own name: PBS's PROXMOX_SAFE_ID, 1 to 32 characters
// (api2/admin/namespace.rs create_namespace).
const NAMESPACE_NAME = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;
const NAME_MAX = 32;

/** Whether a namespace name typed is one PBS refuses; an empty one is not yet any. */
function nameInvalid(name: string): boolean {
  return name !== "" && !(NAMESPACE_NAME.test(name) && name.length <= NAME_MAX);
}

interface NamespaceToolsProps {
  pbsId: string;
  /** The view's datastore. */
  store: string;
  /** The view's namespace: null for every one, "" the root. */
  ns: string | null;
  /** manage:backup on the server's scope: Add and Move. */
  canManage: boolean;
  /** delete:backup on the server's scope: Remove. */
  canDelete: boolean;
  /** Shows another namespace: the parent of one removed, a moved one's new place. */
  onShowNamespace: (ns: string) => void;
}

/**
 * PBS's Content toolbar for namespaces (www/datastore/Content.js): Add
 * Namespace in the datastore, and Remove and Move for the namespace shown.
 * None before PBS 2.2, which has no namespaces; Move from 4.1.9.
 */
export function NamespaceTools({
  pbsId,
  store,
  ns,
  canManage,
  canDelete,
  onShowNamespace,
}: NamespaceToolsProps) {
  const { t } = useTranslation("backup");
  const version = usePBSVersion(pbsId);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<string | null>(null);
  const [deleteGroups, setDeleteGroups] = useState(false);
  const [moving, setMoving] = useState<string | null>(null);
  const [task, setTask] = useState<{ upid: string; title: string } | null>(
    null,
  );
  const deleteMutation = useDeleteNamespace();
  const deleteGroupsId = useId();

  if (!pbsOffers(version, PBS_FEATURES.NAMESPACES)) return null;
  // The root is no namespace to remove or move, as PBS refuses it.
  const picked = ns !== null && ns !== "" ? ns : null;

  return (
    <>
      {canManage && (
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          onClick={() => {
            setAdding(true);
          }}
        >
          <FolderPlus className="h-3.5 w-3.5" />
          {t("namespaceDialogs.add")}
        </Button>
      )}
      {picked !== null &&
        canManage &&
        pbsOffers(version, PBS_FEATURES.MOVE) && (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            onClick={() => {
              setMoving(picked);
            }}
          >
            <FolderInput className="h-3.5 w-3.5" />
            {t("namespaceDialogs.move")}
          </Button>
        )}
      {picked !== null && canDelete && (
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          onClick={() => {
            setRemoving(picked);
          }}
        >
          <FolderMinus className="h-3.5 w-3.5 text-destructive" />
          {t("namespaceDialogs.remove")}
        </Button>
      )}

      {adding && (
        <AddNamespaceDialog
          pbsId={pbsId}
          store={store}
          parent={ns ?? ""}
          onClose={() => {
            setAdding(false);
          }}
        />
      )}

      <TypeToConfirmDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
          setDeleteGroups(false);
        }}
        onConfirm={(target) => {
          // The dialog closes now; a refusal (a namespace PBS left in part,
          // in its own words) is the app's error toast.
          deleteMutation.mutate(
            { pbsId, store, ns: target, deleteGroups },
            {
              onSuccess: () => {
                onShowNamespace(nsParent(target));
              },
            },
          );
        }}
        title={(target) =>
          t("namespaceDialogs.removeTitle", { namespace: target })
        }
        description={(target) =>
          t("namespaceDialogs.removeDescription", { namespace: target, store })
        }
        name={(target) => nsName(target)}
        confirmLabel={t("namespaceDialogs.remove")}
        details={() => (
          <div className="space-y-2">
            <CheckField
              id={deleteGroupsId}
              label={t("namespaceDialogs.deleteGroups")}
              checked={deleteGroups}
              onCheckedChange={setDeleteGroups}
            />
            {deleteGroups && (
              <p className="text-sm text-destructive">
                {t("namespaceDialogs.deleteGroupsWarning")}
              </p>
            )}
          </div>
        )}
      />

      {moving !== null && (
        <MoveNamespaceDialog
          pbsId={pbsId}
          store={store}
          ns={moving}
          onClose={() => {
            setMoving(null);
          }}
          onStarted={(upid, target) => {
            setMoving(null);
            setTask({
              upid,
              title: t("namespaceDialogs.moveTask", {
                namespace: moving,
                target,
              }),
            });
            onShowNamespace(target);
          }}
        />
      )}
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={canManage}
        onClose={() => {
          setTask(null);
        }}
      />
    </>
  );
}

/** PBS's Add Namespace (window/NamespaceEdit.js): Parent Namespace and Namespace Name. */
function AddNamespaceDialog({
  pbsId,
  store,
  parent: shownParent,
  onClose,
}: {
  pbsId: string;
  store: string;
  /** The namespace shown, which PBS offers as the parent. */
  parent: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("backup");
  const parentId = useId();
  const nameId = useId();
  const [parent, setParent] = useState(shownParent);
  const [name, setName] = useState("");
  const create = useCreateNamespace();
  const settle = useSaveOutcome();
  const ready = name !== "" && !nameInvalid(name);

  const handleAdd = () => {
    if (!ready) return;
    const ns = parent === "" ? name : `${parent}/${name}`;
    settle(create.mutateAsync({ pbsId, store, parent, name }), {
      action: t("namespaceDialogs.addingAction", { namespace: ns }),
      onSuccess: onClose,
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("namespaceDialogs.addTitle", { store })}</DialogTitle>
          <DialogDescription>
            {t("namespaceDialogs.addDescription")}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Field label={t("namespaceDialogs.parent")} htmlFor={parentId}>
            <PBSNamespaceSelect
              id={parentId}
              pbsId={pbsId}
              store={store}
              value={parent}
              onChange={setParent}
            />
          </Field>
          <Field
            label={t("namespaceDialogs.name")}
            htmlFor={nameId}
            error={
              nameInvalid(name) ? t("namespaceDialogs.nameInvalid") : undefined
            }
          >
            <Input
              id={nameId}
              value={name}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                setName(e.target.value);
              }}
            />
          </Field>
        </div>
        {create.error !== null && (
          <p className="text-sm text-destructive">{create.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={handleAdd} disabled={!ready || create.isPending}>
            {t("namespaceDialogs.addConfirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * PBS's Move Namespace (window/NamespaceMove.js, 4.1.9): New Parent, New Name,
 * Max Depth (empty: every level), and Merge Groups and Delete Source, ticked.
 * Only what differs from PBS's defaults is sent.
 */
function MoveNamespaceDialog({
  pbsId,
  store,
  ns,
  onClose,
  onStarted,
}: {
  pbsId: string;
  store: string;
  ns: string;
  onClose: () => void;
  onStarted: (upid: string, target: string) => void;
}) {
  const { t } = useTranslation("backup");
  const parentId = useId();
  const nameId = useId();
  const depthId = useId();
  const mergeId = useId();
  const sourceId = useId();
  const [parent, setParent] = useState(nsParent(ns));
  const [name, setName] = useState(nsName(ns));
  const [maxDepth, setMaxDepth] = useState("");
  const [mergeGroups, setMergeGroups] = useState(true);
  const [deleteSource, setDeleteSource] = useState(true);
  const move = useMoveNamespace();
  const settle = useSaveOutcome();

  const target = parent === "" ? name : `${parent}/${name}`;
  const depth = checkInteger(maxDepth, 0, maxDepthLimit(ns));
  const ready = name !== "" && !nameInvalid(name) && depth.ok && target !== ns;

  const handleMove = () => {
    if (!ready) return;
    const body: MoveNamespaceRequest = {
      ns,
      target_ns: target,
      ...(depth.value === null ? {} : { max_depth: depth.value }),
      ...(mergeGroups ? {} : { merge_groups: false }),
      ...(deleteSource ? {} : { delete_source: false }),
    };
    settle(move.mutateAsync({ pbsId, store, body }), {
      action: t("namespaceDialogs.movingAction", { namespace: ns }),
      onSuccess: (result) => {
        onStarted(result.upid, target);
      },
      onError: () => undefined, // shown below from the mutation's state
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>
            {t("namespaceDialogs.moveTitle", { namespace: ns })}
          </DialogTitle>
          <DialogDescription>
            {t("namespaceDialogs.moveDescription", { store })}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <Field label={t("namespaceDialogs.newParent")} htmlFor={parentId}>
            <PBSNamespaceSelect
              id={parentId}
              pbsId={pbsId}
              store={store}
              value={parent}
              onChange={setParent}
              exclude={ns}
            />
          </Field>
          <Field
            label={t("namespaceDialogs.newName")}
            htmlFor={nameId}
            error={
              nameInvalid(name) ? t("namespaceDialogs.nameInvalid") : undefined
            }
          >
            <Input
              id={nameId}
              value={name}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                setName(e.target.value);
              }}
            />
          </Field>
          <Field
            label={t("namespaceDialogs.maxDepth")}
            htmlFor={depthId}
            error={depth.ok ? undefined : depth.error}
          >
            <Input
              id={depthId}
              inputMode="numeric"
              placeholder={t("namespaceDialogs.unlimited")}
              value={maxDepth}
              onChange={(e) => {
                setMaxDepth(e.target.value);
              }}
            />
          </Field>
          <CheckField
            id={mergeId}
            label={t("namespaceDialogs.mergeGroups")}
            hint={t("namespaceDialogs.mergeGroupsHint")}
            checked={mergeGroups}
            onCheckedChange={setMergeGroups}
          />
          <CheckField
            id={sourceId}
            label={t("namespaceDialogs.deleteSource")}
            checked={deleteSource}
            onCheckedChange={setDeleteSource}
          />
        </div>
        {move.error !== null && (
          <p className="text-sm text-destructive">{move.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={handleMove} disabled={!ready || move.isPending}>
            {t("namespaceDialogs.moveConfirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
