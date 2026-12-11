import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { usePermissions } from "@/hooks/usePermissions";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  useCephConfigDB,
  useCephConfigRaw,
  useCephCrushMap,
} from "../api/ceph-queries";

type ConfigView = "file" | "database" | "crush";

/**
 * Proxmox's Configuration panel: ceph.conf, the configuration database and
 * the CRUSH map. The server hides every credential before it answers, so a
 * hidden database value is shown as such, never as an empty setting.
 */
export function CephConfigView({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("ceph");
  // The file and the database are read with manage:ceph (masking cannot be
  // complete, so the read is audited); the CRUSH map is a plain view.
  const { canManage } = usePermissions();
  const mayRead = canManage("ceph");
  const [chosen, setView] = useState<ConfigView>("file");
  const view = mayRead ? chosen : "crush";
  return (
    <div className="space-y-4">
      <Segmented
        aria-label={t("config.view")}
        value={view}
        onValueChange={setView}
        options={[
          ...(mayRead
            ? [
                { value: "file" as const, label: t("config.file") },
                { value: "database" as const, label: t("config.database") },
              ]
            : []),
          { value: "crush" as const, label: t("config.crush") },
        ]}
      />
      {view === "file" && <TextPanel kind="file" clusterId={clusterId} />}
      {view === "database" && <ConfigDatabase clusterId={clusterId} />}
      {view === "crush" && <TextPanel kind="crush" clusterId={clusterId} />}
    </div>
  );
}

function TextPanel({
  kind,
  clusterId,
}: {
  kind: "file" | "crush";
  clusterId: string;
}) {
  const { t } = useTranslation("ceph");
  // Only the shown view is read: ceph.conf needs manage:ceph, so a view-only
  // user's CRUSH view must not fire its 403.
  const file = useCephConfigRaw(clusterId, kind === "file");
  const crush = useCephCrushMap(clusterId, kind === "crush");
  const query = kind === "file" ? file : crush;
  const text = query.data?.text ?? "";
  return (
    <Panel
      title={kind === "file" ? t("config.fileTitle") : t("config.crushTitle")}
    >
      {text !== "" ? (
        <pre className="max-h-[32rem] overflow-auto font-mono text-[12.5px] leading-relaxed whitespace-pre">
          {text}
        </pre>
      ) : (
        <QueryStateNotice
          query={query}
          subject={
            kind === "file" ? t("config.fileTitle") : t("config.crushTitle")
          }
          empty={
            kind === "file" ? t("config.emptyFile") : t("config.emptyCrush")
          }
        />
      )}
    </Panel>
  );
}

function ConfigDatabase({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("ceph");
  const query = useCephConfigDB(clusterId);
  const [filter, setFilter] = useState("");
  const rows = useMemo(() => {
    const all = query.data ?? [];
    const needle = filter.trim().toLowerCase();
    if (needle === "") return all;
    return all.filter(
      (e) =>
        e.section.toLowerCase().includes(needle) ||
        e.name.toLowerCase().includes(needle),
    );
  }, [query.data, filter]);
  const total = query.data?.length ?? 0;
  return (
    <Panel
      flush
      title={t("config.dbTitle")}
      aside={total > 0 ? t("config.count", { count: total }) : undefined}
      actions={
        <Input
          aria-label={t("config.filter")}
          placeholder={t("config.filter")}
          value={filter}
          onChange={(e) => {
            setFilter(e.target.value);
          }}
          className="h-8 w-56"
        />
      }
    >
      {total === 0 ? (
        <div className="p-4">
          <QueryStateNotice
            query={query}
            subject={t("config.dbTitle")}
            empty={t("config.empty")}
          />
        </div>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("config.section")}</TableHead>
              <TableHead>{t("config.name")}</TableHead>
              <TableHead>{t("config.value")}</TableHead>
              <TableHead className="hidden md:table-cell">
                {t("config.level")}
              </TableHead>
              <TableHead className="hidden md:table-cell">
                {t("config.runtime")}
              </TableHead>
              <TableHead className="hidden md:table-cell">
                {t("config.mask")}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((e) => (
              <TableRow key={`${e.section}|${e.name}|${e.mask ?? ""}`}>
                <TableCell>{e.section}</TableCell>
                <TableCell className="font-mono text-[12.5px]">
                  {e.name}
                </TableCell>
                <TableCell className="font-mono text-[12.5px] break-all">
                  {e.masked && e.value === "" ? (
                    <Badge variant="secondary" title={t("config.hiddenHint")}>
                      {t("config.hidden")}
                    </Badge>
                  ) : (
                    e.value
                  )}
                </TableCell>
                <TableCell className="hidden md:table-cell">
                  {e.level ?? ""}
                </TableCell>
                <TableCell className="hidden md:table-cell">
                  {e.can_update_at_runtime ? t("config.yes") : t("config.no")}
                </TableCell>
                <TableCell className="hidden font-mono text-[12.5px] md:table-cell">
                  {e.mask ?? ""}
                </TableCell>
              </TableRow>
            ))}
            {rows.length === 0 && (
              <TableRow className="hover:bg-transparent">
                <TableCell
                  colSpan={6}
                  className="py-8 text-center text-muted-foreground"
                >
                  {t("config.noMatch")}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      )}
    </Panel>
  );
}
