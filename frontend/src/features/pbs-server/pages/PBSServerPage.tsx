import { Suspense, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router-dom";
import { DatabaseBackup, ServerOff } from "lucide-react";
import { EmptyState } from "@/components/EmptyState";
import { HelpLink } from "@/components/HelpLink";
import { DetailHeader, Fact, StatusFact } from "@/components/page/DetailHeader";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiClientError } from "@/lib/api-client";
import { formatUptime } from "@/lib/format";
import {
  usePBSDatastoreStatus,
  usePBSNodeStatus,
  usePBSServers,
} from "@/features/backup/api/backup-queries";
import { DeletePBSServerDialog } from "@/features/backup/components/DeletePBSServerDialog";
import { EditPBSServerDialog } from "@/features/backup/components/EditPBSServerDialog";
import { ServerActions } from "@/features/backup/components/ServerActions";
import { usePBSVersion } from "@/features/backup/lib/pbs-version";
import { PBSMissingPrivileges } from "../components/PBSMissingPrivileges";
import { PBSServerTabs } from "../components/PBSServerTabs";
import { SameServerBadge } from "../components/SameServerBadge";
import { missingNeeds, usePBSProbe } from "../api/pbs-server-queries";
import { PBS_HEADER_ITEMS } from "../header-items";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import { visibleEntries } from "../lib/visible";

const BACKUP_PBS = "/backup?provider=pbs";

/**
 * One Proxmox Backup Server's page: its header (name, state, version, uptime,
 * what can be done to it) and the tabs of tabs.ts under it.
 */
export function PBSServerPage() {
  const { t } = useTranslation("pbs-server");
  const { pbsId = "" } = useParams<{ pbsId: string }>();
  const navigate = useNavigate();
  const serversQuery = usePBSServers();
  const server = serversQuery.data?.find((srv) => srv.id === pbsId);
  const can = usePBSServerCan(pbsId);
  const version = usePBSVersion(pbsId);
  const dsStatus = usePBSDatastoreStatus(pbsId);
  const nodeStatus = usePBSNodeStatus(pbsId);
  const probe = usePBSProbe(pbsId);
  const [editOpen, setEditOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);

  // A server this page showed and the list no longer holds was deleted, here
  // or in another tab: go back to Backup rather than to a dead page.
  const wasListed = useRef(false);
  useEffect(() => {
    if (server !== undefined) {
      wasListed.current = true;
    } else if (wasListed.current && serversQuery.isSuccess) {
      void navigate(BACKUP_PBS, { replace: true });
    }
  }, [server, serversQuery.isSuccess, navigate]);

  if (serversQuery.isLoading) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-4 w-64" />
        <Skeleton className="h-11 w-96" />
        <Skeleton className="h-64 w-full rounded-[10px]" />
      </div>
    );
  }
  if (server === undefined) {
    return (
      <EmptyState
        icon={ServerOff}
        title={t("frame.notFoundTitle")}
        description={t("frame.notFoundDescription")}
        action={
          <Link to={BACKUP_PBS} className="text-sm underline">
            {t("frame.backToBackup")}
          </Link>
        }
      />
    );
  }

  // The probe tells the three states apart: PBS answered and took the token,
  // answered and refused it, or did not answer. A role that may not read it
  // (no view:pbs) is told what the datastore read says instead: a 404 is a
  // server that did not answer, any other error most often a token missing
  // Datastore.Audit, where the server is up.
  const unreachable =
    dsStatus.isError &&
    dsStatus.error instanceof ApiClientError &&
    dsStatus.error.status === 404;
  const status = probe.data
    ? probe.data.authenticated
      ? { status: "online", label: t("frame.connected") }
      : probe.data.reachable
        ? { status: "degraded", label: t("frame.notAuthenticated") }
        : { status: "offline", label: t("frame.unreachable") }
    : dsStatus.isLoading || probe.isLoading
      ? null
      : unreachable
        ? { status: "offline", label: t("frame.unreachable") }
        : dsStatus.isError
          ? { status: "unknown", label: t("frame.statusUnavailable") }
          : { status: "online", label: t("frame.connected") };
  const missing = missingNeeds(probe.data);
  const uptime = nodeStatus.data?.status?.uptime;

  // Backup reopens on this server, not on whichever is first.
  const backupHere = `${BACKUP_PBS}&server=${encodeURIComponent(pbsId)}`;
  const canEdit = can.server("manage", "pbs");
  const actions = visibleEntries(PBS_HEADER_ITEMS.actions, can, version);
  const banners = visibleEntries(PBS_HEADER_ITEMS.banners, can, version);

  return (
    <div className="space-y-5">
      <DetailHeader
        crumbs={[
          { label: t("frame.backup"), to: backupHere },
          { label: t("frame.product"), to: backupHere },
          { label: server.name },
        ]}
        icon={<DatabaseBackup />}
        title={server.name}
        titleAside={<HelpLink topic="pbsServer" />}
        facts={
          <>
            {status !== null && (
              <StatusFact
                status={status.status}
                label={status.label}
                detail={<PBSMissingPrivileges missing={missing} />}
              />
            )}
            <Fact label={t("frame.url")}>{server.api_url}</Fact>
            {version !== "" && (
              <Fact label={t("frame.version")}>{version}</Fact>
            )}
            {uptime !== undefined && (
              <Fact label={t("frame.uptime")}>{formatUptime(uptime)}</Fact>
            )}
            <SameServerBadge server={server} />
          </>
        }
        actions={
          <>
            <ServerActions
              name={server.name}
              canEdit={canEdit}
              canDelete={can.server("delete", "pbs")}
              onEdit={() => {
                setEditOpen(true);
              }}
              // A viewer is shown the server's settings, read-only.
              onView={() => {
                setEditOpen(true);
              }}
              onDelete={() => {
                setDeleteOpen(true);
              }}
            />
            {actions.map(({ id, component: Action }) => (
              <Suspense key={id} fallback={null}>
                <Action pbsId={pbsId} />
              </Suspense>
            ))}
          </>
        }
      />
      {banners.length > 0 && (
        <div className="space-y-2">
          {banners.map(({ id, component: Banner }) => (
            <Suspense key={id} fallback={null}>
              <Banner pbsId={pbsId} />
            </Suspense>
          ))}
        </div>
      )}
      <EditPBSServerDialog
        server={server}
        open={editOpen}
        onOpenChange={setEditOpen}
        readOnly={!canEdit}
      />
      <DeletePBSServerDialog
        server={server}
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
      />
      <PBSServerTabs pbsId={pbsId} can={can} version={version} />
    </div>
  );
}
