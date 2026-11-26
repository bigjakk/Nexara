import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Panel } from "@/components/page/Panel";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { TaskProgressBanner } from "@/features/vms/components/TaskProgressBanner";
import { useAuth } from "@/hooks/useAuth";
import {
  isNodePVEAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_FEATURES,
} from "@/lib/pve-version";
import type {
  AptChangelogGroup,
  AptPackage,
  AptPackageVersion,
} from "@/types/api";
import { PackagePreviewTable } from "./PackagePreviewTable";
import {
  useNodePackageChangelog,
  useNodePackagePreview,
  useNodePackageVersions,
  useNodeUpdateChangelogs,
  useRefreshNodePackages,
  useRollingUpdateJob,
  useRollingUpdateNodes,
  useSSHConfigured,
  useStartInPlaceNodeUpdate,
} from "../api/rolling-update-queries";
import { securityPackageCount } from "../lib/packages";

/** Why the started job waits or was paused, as its own page says it. */
function JobHold({ clusterId, jobId }: { clusterId: string; jobId: string }) {
  const { t } = useTranslation("security");
  const job = useRollingUpdateJob(clusterId, jobId).data;
  const waiting = useRollingUpdateNodes(clusterId, jobId).data?.find(
    (n) => n.ceph_wait_reason,
  );
  return (
    <>
      {job?.status === "paused" && job.pause_reason && (
        <p className="text-sm text-amber-700 dark:text-amber-400">
          {job.pause_reason}
        </p>
      )}
      {job?.status === "running" && waiting?.ceph_wait_reason && (
        <p className="text-sm text-amber-700 dark:text-amber-400">
          {t("nodeWaitingForCephReason", { reason: waiting.ceph_wait_reason })}
        </p>
      )}
    </>
  );
}

/** A pending package's changelog, as the node's apt-get changelog prints it. */
function ChangelogDialog({
  clusterId,
  nodeName,
  pkg,
  onClose,
}: {
  clusterId: string;
  nodeName: string;
  pkg: AptPackage | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("security");
  const query = useNodePackageChangelog(clusterId, nodeName, pkg);
  const text = query.data?.changelog;
  return (
    <Dialog
      open={pkg !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {t("nodeUpdatePanel.changelogTitle", {
              name: pkg?.Package ?? "",
              version: pkg?.Version ?? "",
            })}
          </DialogTitle>
        </DialogHeader>
        {text !== undefined && text !== "" ? (
          <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap font-mono text-xs">
            {text}
          </pre>
        ) : (
          <QueryStateNotice
            query={query}
            subject={t("nodeUpdatePanel.changelogSubject")}
            empty={t("nodeUpdatePanel.changelogEmpty")}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

/** A source package's group of All Changelogs, as a Debian changelog reads. */
function ChangelogGroup({ group }: { group: AptChangelogGroup }) {
  const { t } = useTranslation("security");
  return (
    <section className="space-y-2">
      <h3 className="font-mono text-sm font-semibold">
        {group.source ?? group.packages.map((p) => p.package).join(", ")}
      </h3>
      <p className="text-xs text-muted-foreground">
        {group.packages
          .map(
            (p) =>
              `${p.package} ${p["old-version"] ?? ""} → ${p["new-version"] ?? ""}`,
          )
          .join(", ")}
      </p>
      {group.error && <p className="text-xs text-destructive">{group.error}</p>}
      {group["unlisted-version"] && (
        <p className="text-xs text-muted-foreground">
          {t("nodeUpdatePanel.unlistedVersion")}
        </p>
      )}
      {group.entries.map((e) => (
        <pre
          key={`${e.package} ${e.version}`}
          className="whitespace-pre-wrap font-mono text-xs"
        >
          {`${e.package} (${e.version}) ${e.distributions}${e.urgency ? `; urgency=${e.urgency}` : ""}\n\n${e.changes}${e.maintainer ? `\n\n -- ${e.maintainer}${e.date ? `  ${e.date}` : ""}` : ""}`}
        </pre>
      ))}
    </section>
  );
}

/** Proxmox's All Changelogs: the changelog entries of every pending update. */
function ChangelogsDialog({
  clusterId,
  nodeName,
  open,
  onOpenChange,
}: {
  clusterId: string;
  nodeName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation("security");
  const query = useNodeUpdateChangelogs(clusterId, nodeName, open);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>{t("nodeUpdatePanel.changelogsTitle")}</DialogTitle>
        </DialogHeader>
        {query.data && query.data.length > 0 ? (
          <div className="max-h-[65vh] space-y-5 overflow-auto">
            {query.data.map((g) => (
              <ChangelogGroup
                key={g.source ?? g.packages.map((p) => p.package).join(",")}
                group={g}
              />
            ))}
          </div>
        ) : (
          <QueryStateNotice
            query={query}
            subject={t("nodeUpdatePanel.changelogsSubject")}
            empty={t("nodeUpdatePanel.changelogsEmpty")}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

/**
 * Proxmox's Package versions: each important package's installed version, as
 * pveversion -v prints them.
 */
function VersionsDialog({
  clusterId,
  nodeName,
  open,
  onOpenChange,
}: {
  clusterId: string;
  nodeName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation("security");
  const query = useNodePackageVersions(clusterId, nodeName, open);
  const line = (p: AptPackageVersion) => {
    const version =
      p.OldVersion && p.CurrentState === "Installed"
        ? p.OldVersion
        : t("nodeUpdatePanel.notInstalled");
    if (p.RunningKernel) {
      return `${p.Package}: ${version} (${t("nodeUpdatePanel.runningKernel", { kernel: p.RunningKernel })})`;
    }
    if (p.ManagerVersion) {
      return `${p.Package}: ${version} (${t("nodeUpdatePanel.runningVersion", { version: p.ManagerVersion })})`;
    }
    return `${p.Package}: ${version}`;
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("nodeUpdatePanel.versions")}</DialogTitle>
        </DialogHeader>
        {query.data && query.data.length > 0 ? (
          <pre className="max-h-[60vh] overflow-auto font-mono text-xs">
            {query.data.map(line).join("\n")}
          </pre>
        ) : (
          <QueryStateNotice
            query={query}
            subject={t("nodeUpdatePanel.versionsSubject")}
            empty={t("nodeUpdatePanel.versionsEmpty")}
          />
        )}
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              onOpenChange(false);
            }}
          >
            {t("nodeUpdatePanel.close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Pending apt updates for one node, and a way to apply them to that node alone.
 *
 * This runs the same machinery the cluster-wide rolling update runs — same SSH
 * path, same job rows, same progress view — with drain_guests off, so the node
 * is upgraded where it stands instead of being emptied first. That is the only
 * shape a single-node cluster can run at all: the drain picks a migration
 * target from the other online nodes and fails the job outright when there
 * isn't one.
 */
export function NodeUpdatePanel({
  clusterId,
  nodeName,
  clusterPveVersion,
  nodePveVersion,
}: {
  clusterId: string;
  nodeName: string;
  /** The cluster's release; with nodePveVersion it decides All changelogs. */
  clusterPveVersion: string;
  /** This node's own pve-manager version, as the node list carries it. */
  nodePveVersion: string;
}) {
  const { t } = useTranslation("security");
  const queryClient = useQueryClient();
  const [confirmOpen, setConfirmOpen] = useState(false);
  // Proxmox's Refresh, Changelog and Package versions.
  const refresh = useRefreshNodePackages(clusterId, nodeName);
  const [refreshUpid, setRefreshUpid] = useState<string | null>(null);
  const [changelogOf, setChangelogOf] = useState<AptPackage | null>(null);
  const [versionsOpen, setVersionsOpen] = useState(false);
  const [changelogsOpen, setChangelogsOpen] = useState(false);

  const query = useNodePackagePreview(clusterId, nodeName);
  const { data: packages } = query;

  const { canManage } = useAuth();
  const ssh = useSSHConfigured(clusterId, canManage("rolling_update"));

  const update = useStartInPlaceNodeUpdate();

  const count = packages?.length ?? 0;
  const securityCount = securityPackageCount(packages);

  // The upgrade runs over SSH, so it needs the cluster's stored credentials —
  // the same ones the rolling update needs, configured in Security settings.
  //
  // "Could not check" is kept distinct from "not configured": when the read
  // fails, leave the button enabled and let the create endpoint speak; it
  // returns a precise message if they really are missing, which the app's
  // error toast shows.
  const sshUnknown = ssh.unknown;
  const hasSSH = ssh.configured;
  const sshMissing = ssh.missing;
  const allowed = canManage("rolling_update");
  // Storing the credentials takes manage:ssh_credentials, apart from the update.
  const canAddCredentials = canManage("ssh_credentials");
  const busy = update.isPending;

  function applyUpdates() {
    update.mutate({ clusterId, nodeName });
  }

  const hasTable = count > 0 && packages !== undefined;
  // All Changelogs reads apt/update-changelogs, which Proxmox VE 9.3 brought;
  // the cluster's release is its API node's, so mid-upgrade this node's own
  // version decides too. A version not known yet is asked anyway.
  const changelogsKnown =
    (!isPVEVersionKnown(clusterPveVersion) ||
      isPVEAtLeast(clusterPveVersion, PVE_FEATURES.APT_UPDATE_CHANGELOGS)) &&
    (!isPVEVersionKnown(nodePVEVersion(nodePveVersion)) ||
      isNodePVEAtLeast(nodePveVersion, PVE_FEATURES.APT_UPDATE_CHANGELOGS));

  return (
    <Panel
      flush
      title="Pending updates"
      aside={
        count > 0 ? (
          <>
            {count} {count === 1 ? "package" : "packages"}
            {securityCount > 0 && (
              <span className="text-amber-700 dark:text-amber-400">
                , {securityCount} security
              </span>
            )}
          </>
        ) : undefined
      }
      actions={
        <>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setVersionsOpen(true);
            }}
          >
            {t("nodeUpdatePanel.versions")}
          </Button>
          {/* Proxmox needs Sys.Modify on the node for both. */}
          {allowed && (
            <Button
              variant="outline"
              size="sm"
              disabled={refresh.isPending}
              onClick={() => {
                refresh.mutate(undefined, {
                  onSuccess: (data) => {
                    setRefreshUpid(data.upid);
                  },
                });
              }}
            >
              {refresh.isPending ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <RefreshCw className="h-3.5 w-3.5" />
              )}
              {t("nodeUpdatePanel.refresh")}
            </Button>
          )}
          {count > 0 && allowed && changelogsKnown && (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setChangelogsOpen(true);
              }}
            >
              {t("nodeUpdatePanel.changelogs")}
            </Button>
          )}
          {count > 0 && allowed && (
            <Button
              // Outline: the node page's header holds the screen's primary.
              variant="outline"
              size="sm"
              disabled={(!hasSSH && !sshUnknown) || busy}
              title={
                sshMissing
                  ? "This cluster has no SSH credentials yet"
                  : undefined
              }
              onClick={() => {
                setConfirmOpen(true);
              }}
            >
              {busy && <Loader2 className="mr-2 h-3.5 w-3.5 animate-spin" />}
              Update this node
            </Button>
          )}
        </>
      }
    >
      {/* Rendered in place of the table, never alongside it, so a read that
          failed can never be mistaken for a node with nothing pending — the
          distinction this panel is read for. */}
      {refreshUpid !== null && (
        <div className="px-[18px] pb-3">
          <TaskProgressBanner
            clusterId={clusterId}
            upid={refreshUpid}
            onComplete={() => {
              void queryClient.invalidateQueries({
                queryKey: ["node-packages", clusterId, nodeName],
              });
            }}
          />
        </div>
      )}
      {hasTable ? (
        <PackagePreviewTable
          packages={packages}
          onChangelog={allowed ? setChangelogOf : undefined}
        />
      ) : (
        <div className="px-[18px] pb-1 text-sm">
          <QueryStateNotice
            query={query}
            subject="pending updates"
            empty={
              <span className="flex items-center gap-[7px]">
                <span
                  aria-hidden="true"
                  className="h-2 w-2 shrink-0 rounded-full bg-emerald-500"
                />
                Up to date — no pending packages.
              </span>
            }
          />
        </div>
      )}

      <div className="space-y-2 px-[18px] empty:hidden [&>*:first-child]:pt-3">
        {/* Only a role that may update the node has the credentials read, so
            only it can know they are missing. */}
        {count > 0 && allowed && sshMissing && (
          <p className="text-sm text-muted-foreground">
            Applying updates needs SSH credentials for this cluster.
            {canAddCredentials && (
              <>
                {" "}
                Add them under{" "}
                <Link to="/security" className="underline">
                  Security
                </Link>
                .
              </>
            )}
          </p>
        )}

        {update.isSuccess && !busy && (
          <p className="text-sm text-muted-foreground">
            Update started.{" "}
            {/* Deep-linked: /security lands on the vulnerabilities tab by
                default, and the job is what the operator wants to see. */}
            <Link
              to={`/security?tab=rolling-updates&cluster=${update.data.cluster_id}&job=${update.data.id}`}
              className="underline"
            >
              Watch its progress
            </Link>
            .
          </p>
        )}
        {update.isSuccess && (
          <JobHold clusterId={update.data.cluster_id} jobId={update.data.id} />
        )}
      </div>

      <ChangelogDialog
        clusterId={clusterId}
        nodeName={nodeName}
        pkg={changelogOf}
        onClose={() => {
          setChangelogOf(null);
        }}
      />
      <VersionsDialog
        clusterId={clusterId}
        nodeName={nodeName}
        open={versionsOpen}
        onOpenChange={setVersionsOpen}
      />
      <ChangelogsDialog
        clusterId={clusterId}
        nodeName={nodeName}
        open={changelogsOpen}
        onOpenChange={setChangelogsOpen}
      />

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Update {nodeName} in place?</AlertDialogTitle>
            {/* Says that it skips the drain: that is the difference from a
                rolling update, and the button does not show it. */}
            <AlertDialogDescription asChild>
              <div className="space-y-3 text-sm">
                <p>
                  Runs <code>apt dist-upgrade</code> on {nodeName} over SSH,
                  applying {count} pending{" "}
                  {count === 1 ? "package" : "packages"}.{" "}
                  <strong>Guests stay running on this node</strong>; to move
                  them to another node first, start a rolling update from
                  Security instead.
                </p>
                <p>
                  The node is not rebooted; if it needs a reboot, it is marked
                  Reboot required.
                </p>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction onClick={applyUpdates}>
              Update in place
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Panel>
  );
}
