import { useTranslation } from "react-i18next";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { usePBSEncryptionKeys } from "@/features/pbs-server/encryption-keys/pbs-key-queries";
import type { SyncJobForm } from "../lib/sync-job";

/** The value the active key select holds for "None", which Radix cannot as "". */
const NONE = "none";

/**
 * The sync job's Encryption tab (www/window/SyncJobEdit.js): a push job's
 * active key, and the associated keys of a push or the decryption keys of a
 * pull, archived ones included, from the server's encryption keys list.
 */
export function SyncJobEncryptionTab({
  form,
  keys,
  canManage,
  onChange,
}: {
  /** manage:pbs on the server: the keys are its holders' to set. */
  canManage: boolean;
  form: SyncJobForm;
  keys: ReturnType<typeof usePBSEncryptionKeys>;
  onChange: (next: Partial<SyncJobForm>) => void;
}) {
  const { t } = useTranslation("backup");
  const push = form.direction === "push";
  const list = keys.data ?? [];
  // An active key is one that is not archived; one the job already has stays pickable.
  const active = list.filter(
    (k) => k["archived-at"] === undefined || k.id === form.activeKey,
  );
  const ids = new Set(list.map((k) => k.id));
  // A key the job names that this list does not (no Sys.Audit on it) stays listed.
  const unlisted = [form.activeKey, ...form.associatedKeys].filter(
    (id) => id !== "" && !ids.has(id),
  );
  const toggle = (id: string, on: boolean) => {
    onChange({
      associatedKeys: on
        ? [...form.associatedKeys, id]
        : form.associatedKeys.filter((k) => k !== id),
    });
  };
  return (
    <div className="space-y-4">
      {keys.isError && (
        <p role="alert" className="text-sm text-destructive">
          {t("syncJobs.encryption.readFailed")}
        </p>
      )}
      {!canManage && (
        <p className="text-sm text-muted-foreground">
          {t("syncJobs.encryption.needsManage")}
        </p>
      )}
      {push && (
        <div className="space-y-2">
          <Label>{t("syncJobs.encryption.active")}</Label>
          <Select
            value={form.activeKey === "" ? NONE : form.activeKey}
            disabled={!canManage}
            onValueChange={(v) => {
              onChange({ activeKey: v === NONE ? "" : v });
            }}
          >
            <SelectTrigger aria-label={t("syncJobs.encryption.active")}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={NONE}>
                {t("syncJobs.encryption.none")}
              </SelectItem>
              {[...new Set([...active.map((k) => k.id), form.activeKey])]
                .filter((id) => id !== "")
                .map((id) => (
                  <SelectItem key={id} value={id}>
                    {id}
                  </SelectItem>
                ))}
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-foreground">
            {t("syncJobs.encryption.pushActiveHint")}
          </p>
        </div>
      )}
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">
          {t(
            push
              ? "syncJobs.encryption.associated"
              : "syncJobs.encryption.decryption",
          )}
        </legend>
        <div className="max-h-40 space-y-1.5 overflow-y-auto rounded-md border p-2.5">
          {list.length === 0 && unlisted.length === 0 && (
            <p className="text-sm text-muted-foreground">
              {t("syncJobs.encryption.noKeys")}
            </p>
          )}
          {[...list.map((k) => k.id), ...unlisted].map((id) => {
            const archived =
              list.find((k) => k.id === id)?.["archived-at"] !== undefined;
            return (
              <label key={id} className="flex items-center gap-2 text-sm">
                <Checkbox
                  disabled={!canManage}
                  checked={form.associatedKeys.includes(id)}
                  onCheckedChange={(on) => {
                    toggle(id, on === true);
                  }}
                />
                {id}
                {archived && (
                  <span className="text-xs text-muted-foreground">
                    {t("syncJobs.encryption.archived")}
                  </span>
                )}
              </label>
            );
          })}
        </div>
        <p className="text-xs text-muted-foreground">
          {t(
            push
              ? "syncJobs.encryption.pushAssociatedHint"
              : "syncJobs.encryption.pullHint",
          )}
        </p>
      </fieldset>
    </div>
  );
}
