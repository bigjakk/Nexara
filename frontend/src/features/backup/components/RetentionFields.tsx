import { useTranslation } from "react-i18next";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { Input } from "@/components/ui/input";
import { RETENTION_KEYS } from "../lib/prune-summary";
import type { RetentionDraft, RetentionErrors } from "../lib/retention";

interface RetentionFieldsProps {
  draft: RetentionDraft;
  onChange: (patch: Partial<RetentionDraft>) => void;
  errors?: RetentionErrors | undefined;
  /** Prefixes the control ids, so two forms on a page never share one. */
  idPrefix?: string;
  disabled?: boolean;
  /** Leaves out "Keep all backups": PBS's own prune options have none. */
  hideKeepAll?: boolean;
}

/** "Keep all backups" and the six keep counts, as Proxmox's retention panel has them. */
export function RetentionFields({
  draft,
  onChange,
  errors,
  idPrefix = "backup",
  disabled = false,
  hideKeepAll = false,
}: RetentionFieldsProps) {
  const { t } = useTranslation("backup");
  const keepAll = !hideKeepAll && draft.keepAll;
  return (
    <>
      {!hideKeepAll && (
        <CheckField
          id={`${idPrefix}-keep-all`}
          label={t("retentionFields.keepAll")}
          checked={draft.keepAll}
          disabled={disabled}
          onCheckedChange={(checked) => {
            onChange({ keepAll: checked });
          }}
        />
      )}
      <FieldGrid className="sm:grid-cols-3">
        {RETENTION_KEYS.map(([key]) => (
          <Field
            key={key}
            label={t(`retentionFields.${key}`)}
            htmlFor={`${idPrefix}-${key}`}
            error={keepAll ? undefined : errors?.[key]}
          >
            <Input
              id={`${idPrefix}-${key}`}
              inputMode="numeric"
              disabled={disabled || keepAll}
              value={draft.keep[key]}
              onChange={(e) => {
                onChange({ keep: { ...draft.keep, [key]: e.target.value } });
              }}
            />
          </Field>
        ))}
      </FieldGrid>
    </>
  );
}
