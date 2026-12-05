import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { CheckField, Field } from "@/components/page/Field";
import { selectClass } from "@/components/realms/RealmShell";
import {
  REMOVE_VANISHED,
  joinRemoveVanished,
  parsePropertyString,
  syncDefaults,
} from "@/components/realms/realm-forms";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useTaskLogStore } from "@/stores/task-log-store";
import { useAccessDomain } from "../../api/access-queries";
import { SelfCredentialConfirm } from "../SelfCredentialConfirm";
import { isOverridable } from "../selfCredentialRefusal";
import {
  useSyncAccessRealm,
  type SyncAccessRealmBody,
} from "./useSyncAccessRealm";

const SCOPES = ["users", "groups", "both"] as const;

const vanishedLabel = {
  acl: "realms.details.vanishedAcl",
  entry: "realms.details.vanishedEntry",
  properties: "realms.details.vanishedProperties",
} as const;

/**
 * Proxmox's Realm Sync window (dc/SyncWindow.js): Scope, Enable new and Remove
 * vanished, from the realm's own defaults; Preview runs a dry run, Sync the sync,
 * each as a task. A sync that removes anything asks first, and one that reaches
 * Nexara's own token user (its realm, or a group of the realm it is in) asks for
 * the override, whatever Remove vanished says.
 */
export function RealmSyncDialog({
  clusterId,
  realm,
  onClose,
}: {
  clusterId: string;
  realm: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("access");
  const read = useAccessDomain(clusterId, realm);
  // The defaults the confirm applies are the ones Proxmox holds now.
  const readFresh = read.isSuccess && !read.isFetching;
  const sync = useSyncAccessRealm(clusterId, realm);
  const settle = useSaveOutcome();
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);
  const focused = useTaskLogStore((s) => s.focusedTask);
  // A preview's task shows in its own window; this one waits behind it, as
  // Proxmox's does, and comes back with its choices when that closes.
  const [previewUpid, setPreviewUpid] = useState<string | null>(null);
  const hidden = previewUpid !== null && focused?.upid === previewUpid;
  const [edited, setEdited] = useState<{
    scope: string;
    enableNew: boolean;
    removeVanished: Set<string>;
  } | null>(null);
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [override, setOverride] = useState<{
    message: string;
    body: SyncAccessRealmBody;
  } | null>(null);

  const options = read.data?.["sync-defaults-options"];
  const defaults = syncDefaults(options);
  const scope =
    edited?.scope ?? parsePropertyString(options).get("scope") ?? "";
  const enableNew = edited?.enableNew ?? defaults.enableNew !== "false";
  const removeVanished = edited?.removeVanished ?? defaults.removeVanished;
  const removes = removeVanished.size > 0;

  const run = (dryRun: boolean, force = false, again?: SyncAccessRealmBody) => {
    if (!readFresh) return;
    setError("");
    const body: SyncAccessRealmBody = again ?? {
      ...(scope !== "" ? { scope } : {}),
      enable_new: enableNew,
      remove_vanished: removes ? joinRemoveVanished(removeVanished) : "none",
      dry_run: dryRun,
    };
    settle(sync.mutateAsync({ body, force }), {
      action: t("realms.sync.syncing", { realm }),
      onSuccess: (res) => {
        setOverride(null);
        setPreviewUpid(body.dry_run ? res.upid : null);
        setFocusedTask({
          clusterId,
          upid: res.upid,
          description: t(
            body.dry_run ? "realms.sync.previewTask" : "realms.sync.syncTask",
            { realm },
          ),
        });
        if (!body.dry_run) onClose();
      },
      onError: (err) => {
        if (!force && isOverridable(err)) {
          setOverride({ message: err.message, body });
          return;
        }
        setOverride(null);
        setError(describeError(err) || t("realms.sync.failed"));
      },
    });
  };

  return (
    <>
      <Dialog
        open={override === null && !hidden}
        onOpenChange={(open) => {
          if (!open) onClose();
        }}
      >
        <DialogContent className="max-w-xl">
          <DialogHeader>
            <DialogTitle>{t("realms.sync.title", { realm })}</DialogTitle>
            <DialogDescription>{t("realms.sync.body")}</DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <Field label={t("realms.sync.scope")} htmlFor="realm-sync-scope">
              <select
                id="realm-sync-scope"
                className={selectClass}
                value={scope}
                onChange={(e) => {
                  setEdited({
                    scope: e.target.value,
                    enableNew,
                    removeVanished,
                  });
                }}
              >
                <option value="" disabled>
                  {t("realms.sync.scopeChoose")}
                </option>
                {SCOPES.map((s) => (
                  <option key={s} value={s}>
                    {t(
                      s === "users"
                        ? "realms.details.scopeUsers"
                        : s === "groups"
                          ? "realms.details.scopeGroups"
                          : "realms.details.scopeBoth",
                    )}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              label={t("realms.sync.enableNew")}
              htmlFor="realm-sync-enable-new"
            >
              <select
                id="realm-sync-enable-new"
                className={selectClass}
                value={enableNew ? "true" : "false"}
                onChange={(e) => {
                  setEdited({
                    scope,
                    enableNew: e.target.value === "true",
                    removeVanished,
                  });
                }}
              >
                <option value="true">{t("common:yes")}</option>
                <option value="false">{t("common:no")}</option>
              </select>
            </Field>
            <div className="space-y-2">
              <p className="text-sm font-medium">
                {t("realms.sync.removeVanished")}
              </p>
              {REMOVE_VANISHED.map((option) => (
                <CheckField
                  key={option}
                  id={`realm-sync-vanished-${option}`}
                  label={t(vanishedLabel[option])}
                  checked={removeVanished.has(option)}
                  onCheckedChange={(checked) => {
                    const next = new Set(removeVanished);
                    if (checked) next.add(option);
                    else next.delete(option);
                    setEdited({ scope, enableNew, removeVanished: next });
                  }}
                />
              ))}
            </div>
            <p className="text-sm text-muted-foreground">
              {t("realms.sync.defaultsHint")}
            </p>
          </div>
          {read.isError && (
            <p role="alert" className="text-sm text-destructive">
              {describeError(read.error) || t("realms.details.loadFailed")}
            </p>
          )}
          {error !== "" && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              {t("common:cancel")}
            </Button>
            <Button
              variant="outline"
              disabled={sync.isPending || !readFresh || scope === ""}
              onClick={() => {
                run(true);
              }}
            >
              {t("realms.sync.preview")}
            </Button>
            <Button
              disabled={sync.isPending || !readFresh || scope === ""}
              onClick={() => {
                if (removes) setConfirming(true);
                else run(false);
              }}
            >
              {t("realms.sync.sync")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <ConfirmDeleteDialog
        target={confirming ? realm : null}
        onClose={() => {
          setConfirming(false);
        }}
        title={() => t("realms.sync.removeTitle", { realm })}
        description={() =>
          t("realms.sync.removeBody", {
            what: joinRemoveVanished(removeVanished),
          })
        }
        confirmLabel={t("realms.sync.sync")}
        onConfirm={() => {
          run(false);
        }}
      />
      {override !== null && (
        <SelfCredentialConfirm
          title={t("realms.sync.overrideTitle")}
          message={override.message}
          confirmValue={realm}
          actionLabel={t("realms.sync.overrideAction")}
          pending={sync.isPending}
          onCancel={() => {
            setOverride(null);
          }}
          onConfirm={() => {
            run(override.body.dry_run, true, override.body);
          }}
        />
      )}
    </>
  );
}
