import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";

/**
 * A network CIDR box with the cluster's own networks to pick from, listed
 * under it and offered as the browser's suggestions: the migration and the
 * replication network, as Proxmox's network selector offers the node's.
 */
export function NetworkField({
  id,
  value,
  onChange,
  suggestions,
  disabled,
}: {
  id: string;
  value: string;
  onChange: (v: string) => void;
  suggestions: readonly string[];
  disabled: boolean;
}) {
  const { t } = useTranslation("clusters");
  const listId = `${id}-networks`;
  return (
    <>
      <Input
        id={id}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        disabled={disabled}
        placeholder={suggestions[0] ?? "10.10.10.0/24"}
        list={listId}
      />
      <datalist id={listId}>
        {suggestions.map((cidr) => (
          <option key={cidr} value={cidr} />
        ))}
      </datalist>
      {suggestions.length > 0 && (
        <div className="flex w-full flex-wrap items-center gap-1.5 text-xs">
          <span className="text-muted-foreground">
            {t("networkField.fromCluster")}
          </span>
          {suggestions.map((cidr) => (
            <button
              key={cidr}
              type="button"
              disabled={disabled}
              onClick={() => {
                onChange(cidr);
              }}
              className="rounded-[5px] bg-foreground/[0.07] px-1.5 py-0.5 font-mono text-xs hover:bg-foreground/[0.12] disabled:cursor-not-allowed disabled:opacity-50"
            >
              {cidr}
            </button>
          ))}
        </div>
      )}
    </>
  );
}
