import { Field } from "@/components/page/Field";
import { Input } from "@/components/ui/input";
import { RetentionFields } from "@/features/backup/components/RetentionFields";
import type {
  StorageRetention,
  StorageRetentionErrors,
} from "../lib/storage-retention";

interface StorageRetentionTabProps {
  value: StorageRetention;
  onChange: (value: StorageRetention) => void;
  errors?: StorageRetentionErrors | undefined;
  idPrefix: string;
  /** A PBS storage: the datastore's own retention is the one to set. */
  isPBS?: boolean;
}

/** Proxmox's Backup Retention tab of the storage editor. */
export function StorageRetentionTab({
  value,
  onChange,
  errors,
  idPrefix,
  isPBS = false,
}: StorageRetentionTabProps) {
  return (
    <div className="space-y-4 pt-2">
      <RetentionFields
        draft={value.retention}
        idPrefix={idPrefix}
        errors={errors?.keep}
        onChange={(patch) => {
          onChange({ ...value, retention: { ...value.retention, ...patch } });
        }}
      />
      <Field
        label="Maximum protected backups"
        htmlFor={`${idPrefix}-max-protected`}
        hint="-1 is unlimited. Left empty: unlimited with the Datastore.Allocate privilege, 5 otherwise."
        error={errors?.maxProtected}
      >
        <Input
          id={`${idPrefix}-max-protected`}
          inputMode="numeric"
          value={value.maxProtected}
          onChange={(e) => {
            onChange({ ...value, maxProtected: e.target.value });
          }}
        />
      </Field>
      <p className="text-xs text-muted-foreground">
        Without any keep option, the node&apos;s vzdump.conf or keep-all is used
        as fallback for backup jobs.
        {isPBS &&
          " It is preferred to configure retention directly on the Proxmox Backup Server."}
      </p>
    </div>
  );
}
