import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { NativeSelect } from "@/components/page/Field";
import { nsLabel } from "../lib/pbs-namespace";
import type { ContentView } from "../lib/pbs-content";

// Option values no datastore or namespace can take: a PBS id has neither "*"
// nor "/", and "" is no datastore's name.
const ALL_STORES = "";
const ALL_NAMESPACES = "*";
const ROOT = "/";

interface SnapshotFiltersProps {
  /** The server's datastores. */
  datastores: readonly string[];
  /** The namespaces below the root to offer, for the view's datastore. */
  namespaces: readonly string[];
  view: ContentView;
  onChange: (view: ContentView) => void;
  /** The view's own actions, at the right of the filters. */
  actions?: ReactNode;
}

/**
 * The Snapshots tab's Datastore and Namespace filters, as PBS's Content view
 * picks a datastore and a namespace, with "all" for either. Another datastore
 * starts again at every namespace: the names are the datastore's own.
 */
export function SnapshotFilters({
  datastores,
  namespaces,
  view,
  onChange,
  actions,
}: SnapshotFiltersProps) {
  const { t } = useTranslation("backup");
  const nsValue =
    view.ns === null ? ALL_NAMESPACES : view.ns === "" ? ROOT : view.ns;
  // A namespace picked that the lists do not hold still shows.
  const offered =
    view.ns === null || view.ns === "" || namespaces.includes(view.ns)
      ? namespaces
      : [...namespaces, view.ns];
  return (
    <div className="flex flex-wrap items-center gap-2 px-[18px] pb-3">
      <NativeSelect
        aria-label={t("pbsContent.datastore")}
        className="h-8 w-auto"
        value={view.store ?? ALL_STORES}
        onChange={(e) => {
          onChange({
            store: e.target.value === ALL_STORES ? null : e.target.value,
            ns: null,
          });
        }}
      >
        <option value={ALL_STORES}>{t("pbsContent.allDatastores")}</option>
        {datastores.map((store) => (
          <option key={store} value={store}>
            {store}
          </option>
        ))}
      </NativeSelect>
      <NativeSelect
        aria-label={t("pbsContent.namespace")}
        className="h-8 w-auto"
        value={nsValue}
        onChange={(e) => {
          const value = e.target.value;
          onChange({
            store: view.store,
            ns: value === ALL_NAMESPACES ? null : value === ROOT ? "" : value,
          });
        }}
      >
        <option value={ALL_NAMESPACES}>{t("pbsContent.allNamespaces")}</option>
        <option value={ROOT}>{nsLabel("")}</option>
        {offered.map((ns) => (
          <option key={ns} value={ns}>
            {ns}
          </option>
        ))}
      </NativeSelect>
      {actions !== undefined && (
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {actions}
        </div>
      )}
    </div>
  );
}
