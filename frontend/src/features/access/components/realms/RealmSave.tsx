import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import type { useRealmSave } from "./useRealmSave";

/** The refusals a save can meet, then Cancel and the save button. */
export function RealmSaveBar({
  save,
  reload,
  onClose,
  onSave,
  disabled,
  pending,
  label,
}: {
  save: ReturnType<typeof useRealmSave>;
  reload?: (() => Promise<boolean>) | undefined;
  onClose: () => void;
  /** Sends the save; true when the weaker connection was confirmed. */
  onSave: (acknowledged: boolean) => void;
  disabled: boolean;
  pending: boolean;
  label: string;
}) {
  const { t } = useTranslation("access");
  return (
    <>
      {save.stale && reload !== undefined && (
        <div className="flex items-center gap-3 text-sm">
          <p className="text-destructive">{t("realms.form.stale")}</p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void reload();
            }}
          >
            {t("realms.form.reload")}
          </Button>
        </div>
      )}
      {save.transport !== null && (
        <div className="space-y-2 rounded-md border border-amber-500/40 p-3 text-sm">
          <p>{save.transport.message}</p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              onSave(true);
            }}
          >
            {t("realms.form.saveAnyway")}
          </Button>
        </div>
      )}
      {save.error !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {save.error}
        </p>
      )}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button
          disabled={disabled || pending}
          onClick={() => {
            onSave(false);
          }}
        >
          {pending ? t("realms.form.working") : label}
        </Button>
      </DialogFooter>
    </>
  );
}
