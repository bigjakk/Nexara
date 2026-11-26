import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { usePBSNamespaces } from "../api/pbs-namespace-queries";
import { nsLabel } from "../lib/pbs-namespace";

// The root's value in the select, as Radix keeps "" for no value. No
// namespace can be "/"; PBS's own selector gives the root that id too.
const ROOT = "/";

interface PBSNamespaceSelectProps {
  id: string;
  pbsId: string;
  /** The datastore whose namespaces are offered; none picked disables it. */
  store: string;
  /** "" is the root namespace. */
  value: string;
  onChange: (ns: string) => void;
  /** A namespace left out with all those below it, as Move leaves its own. */
  exclude?: string | undefined;
  disabled?: boolean | undefined;
}

/**
 * A datastore's namespace, as PBS's NamespaceSelector offers it
 * (www/form/NamespaceSelector.js): the root, then each namespace PBS lets the
 * server's token see. One it cannot list is typed instead.
 */
export function PBSNamespaceSelect({
  id,
  pbsId,
  store,
  value,
  onChange,
  exclude,
  disabled = false,
}: PBSNamespaceSelectProps) {
  const { t } = useTranslation("backup");
  const namespacesQuery = usePBSNamespaces(pbsId, store);

  if (namespacesQuery.isError) {
    return (
      <>
        <Input
          id={id}
          value={value}
          disabled={disabled}
          placeholder={nsLabel("")}
          onChange={(e) => {
            onChange(e.target.value);
          }}
        />
        <p className="text-xs text-muted-foreground">
          {t("pbsNamespace.listFailed")}
        </p>
      </>
    );
  }

  const listed = (namespacesQuery.data ?? [])
    .map((item) => item.ns)
    .filter(
      (ns) =>
        ns !== "" &&
        !(exclude && (ns === exclude || ns.startsWith(`${exclude}/`))),
    );
  // A value PBS does not list, one the token may not see, still shows.
  const options =
    value === "" || listed.includes(value) ? listed : [...listed, value];
  return (
    <Select
      value={value === "" ? ROOT : value}
      onValueChange={(next) => {
        onChange(next === ROOT ? "" : next);
      }}
      disabled={disabled || store === ""}
    >
      <SelectTrigger id={id}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={ROOT}>{nsLabel("")}</SelectItem>
        {options.map((ns) => (
          <SelectItem key={ns} value={ns}>
            {ns}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
