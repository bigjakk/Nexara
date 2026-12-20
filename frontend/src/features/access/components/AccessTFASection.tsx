import { useTranslation } from "react-i18next";

import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatExactDateTime } from "@/lib/format";
import { tfaEntryLocked } from "@/lib/tfa";

import {
  type AccessCapabilities,
  type AccessTFAEntry,
  holdsPrivilege,
  useAccessTFA,
} from "../api/access-queries";

/** The type column of Proxmox's Two Factor view (TfaView.js, Utils.js tfa types). */
const TYPE_LABELS: Record<string, string> = {
  totp: "TOTP",
  u2f: "U2F",
  webauthn: "WebAuthn",
  recovery: "Recovery Keys",
  yubico: "Yubico OTP",
};

/**
 * Every second factor Proxmox shows Nexara's token, as Proxmox's Two Factor
 * view lists them (widget-toolkit panel/TfaView.js): one row per entry, never
 * a key or a code. List only: Proxmox refuses an API token any add, edit
 * or remove of a second factor (allowtoken => 0), whoever holds User.Modify, so
 * there are no buttons for it here.
 */
export function AccessTFASection({
  clusterId,
  capabilities,
}: {
  clusterId: string;
  capabilities: AccessCapabilities;
}) {
  const { t } = useTranslation("access");
  const query = useAccessTFA(clusterId);
  // Proxmox lists every user's only to a caller with User.Modify or Sys.Audit
  // on /access/groups, and otherwise just those of the groups it holds one on.
  const privileges = capabilities.privileges;
  const narrowed =
    privileges !== undefined &&
    !holdsPrivilege(privileges, "/access/groups", "User.Modify") &&
    !holdsPrivilege(privileges, "/access/groups", "Sys.Audit");
  const nowSeconds = Date.now() / 1000;
  const rows = (query.data ?? []).flatMap((u) =>
    u.entries.map((entry: AccessTFAEntry) => ({
      userid: u.userid,
      entry,
      locked: tfaEntryLocked(u, entry.type, nowSeconds),
    })),
  );

  return (
    <Panel
      flush
      title={t("tfa.title")}
      aside={
        rows.length > 0 ? t("tfa.aside", { count: rows.length }) : undefined
      }
    >
      <p className="max-w-[75ch] px-[18px] pb-3 text-[12.5px] text-muted-foreground">
        {t("tfa.listOnly")}
      </p>
      {narrowed && (
        <p className="max-w-[75ch] px-[18px] pb-3 text-[12.5px] text-muted-foreground">
          {t("tfa.listNarrowed")}
        </p>
      )}
      {rows.length === 0 ? (
        <div className="px-[18px] pb-1">
          <QueryStateNotice
            query={query}
            subject={t("tfa.listSubject")}
            empty={t("tfa.none")}
            skeletonClassName="h-24 w-full"
          />
        </div>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("tfa.user")}</TableHead>
              <TableHead>{t("tfa.enabled")}</TableHead>
              <TableHead>{t("tfa.type")}</TableHead>
              <TableHead className="hidden md:table-cell">
                {t("tfa.created")}
              </TableHead>
              <TableHead>{t("tfa.description")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map(({ userid, entry, locked }) => (
              <TableRow key={`${userid}|${entry.id}`}>
                <TableCell className="font-mono text-[12.5px] font-medium">
                  {userid}
                </TableCell>
                <TableCell className="text-muted-foreground">
                  {locked
                    ? t("users.tfaLocked")
                    : entry.enable
                      ? t("common:yes")
                      : t("common:no")}
                </TableCell>
                <TableCell>{TYPE_LABELS[entry.type] ?? entry.type}</TableCell>
                <TableCell className="hidden text-muted-foreground md:table-cell">
                  {formatExactDateTime(entry.created * 1000)}
                </TableCell>
                <TableCell className="text-muted-foreground">
                  {entry.description || "—"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Panel>
  );
}
