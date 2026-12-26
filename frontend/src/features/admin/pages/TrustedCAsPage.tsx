import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, ShieldCheck, Trash2 } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { DateTime } from "@/components/DateTime";
import { EmptyState } from "@/components/EmptyState";
import { PageHeader } from "@/components/page/PageHeader";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  useRemoveCA,
  useTrustedCAs,
  type TrustedCA,
} from "../api/trusted-ca-queries";
import { AdminNav } from "../components/AdminNav";
import { ImportCADialog } from "../components/ImportCADialog";

/** The CA certificates Nexara trusts beside the system's own. */
export function TrustedCAsPage() {
  const { t } = useTranslation("admin");
  const cas = useTrustedCAs();
  const removeCA = useRemoveCA();
  const [importing, setImporting] = useState(false);
  const [removing, setRemoving] = useState<TrustedCA | null>(null);
  const importButton = useRef<HTMLButtonElement>(null);
  const rows = cas.data ?? [];

  return (
    <div>
      <AdminNav />
      <div className="space-y-5">
        <PageHeader
          help="trustedCAs"
          title={t("trustedCAs.title")}
          summary={t("trustedCAs.summary")}
          actions={
            <Button
              ref={importButton}
              onClick={() => {
                setImporting(true);
              }}
            >
              <Plus className="h-4 w-4" />
              {t("trustedCAs.importTitle")}
            </Button>
          }
        />
        {cas.data?.length === 0 ? (
          <EmptyState
            icon={ShieldCheck}
            title={t("trustedCAs.none")}
            description={t("trustedCAs.noneAbout")}
          />
        ) : rows.length === 0 ? (
          <QueryStateNotice
            query={cas}
            subject={t("trustedCAs.subject")}
            empty={null}
          />
        ) : (
          <Panel flush>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("trustedCAs.certificate")}</TableHead>
                  <TableHead>{t("trustedCAs.issuer")}</TableHead>
                  <TableHead>{t("trustedCAs.expires")}</TableHead>
                  <TableHead>{t("trustedCAs.imported")}</TableHead>
                  <TableHead className="w-12">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((ca) => (
                  <TableRow key={ca.id}>
                    <TableCell className="min-w-64">
                      <div className="flex flex-wrap items-center gap-2 font-medium">
                        {ca.name}
                        {!ca.is_ca && (
                          <Badge variant="secondary">
                            {t("trustedCAs.oneServer")}
                          </Badge>
                        )}
                      </div>
                      <div className="break-all font-mono text-[11.5px] text-muted-foreground">
                        {ca.fingerprint}
                      </div>
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {ca.issuer === ca.subject
                        ? t("trustedCAs.itself")
                        : ca.issuer}
                    </TableCell>
                    <TableCell className="whitespace-nowrap">
                      {Date.parse(ca.not_after) < Date.now() ? (
                        <Badge variant="destructive">
                          {t("trustedCAs.expired")}
                        </Badge>
                      ) : (
                        <DateTime value={ca.not_after} kind="date" />
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      <DateTime value={ca.created_at} kind="date" />
                    </TableCell>
                    <TableCell>
                      <Button
                        aria-label={t("trustedCAs.removeLabel", {
                          name: ca.name,
                        })}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8"
                        disabled={
                          removeCA.isPending && removeCA.variables === ca.id
                        }
                        onClick={() => {
                          setRemoving(ca);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Panel>
        )}
      </div>

      {importing && (
        <ImportCADialog
          onClose={() => {
            setImporting(false);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(ca) => {
          removeCA.mutate(ca.id, {
            onSuccess: () => {
              toast.success(t("trustedCAs.removed", { name: ca.name }));
            },
          });
        }}
        title={(ca) => t("trustedCAs.removeTitle", { name: ca.name })}
        description={() => t("trustedCAs.removeAbout")}
        confirmLabel={t("common:remove")}
        fallbackFocus={() => importButton.current}
      />
    </div>
  );
}
