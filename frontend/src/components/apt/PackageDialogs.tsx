import { useTranslation } from "react-i18next";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { HostRef } from "@/lib/host-ref";
import type {
  AptChangelogGroup,
  AptPackage,
  AptPackageVersion,
} from "@/types/api";
import {
  usePackageChangelog,
  usePackageVersions,
  useUpdateChangelogs,
} from "./apt-queries";

/** A pending package's changelog, as the node's apt-get changelog prints it. */
export function ChangelogDialog({
  host,
  pkg,
  onClose,
}: {
  host: HostRef;
  pkg: AptPackage | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("security");
  const query = usePackageChangelog(host, pkg);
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
export function ChangelogGroup({ group }: { group: AptChangelogGroup }) {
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
      <ChangelogEntries entries={group.entries} />
    </section>
  );
}

/** The entries of a changelog, each as a Debian changelog prints it. */
export function ChangelogEntries({
  entries,
}: {
  entries: AptChangelogGroup["entries"];
}) {
  return (
    <>
      {entries.map((e) => (
        <pre
          key={`${e.package} ${e.version}`}
          className="whitespace-pre-wrap font-mono text-xs"
        >
          {`${e.package} (${e.version}) ${e.distributions}${e.urgency ? `; urgency=${e.urgency}` : ""}\n\n${e.changes}${e.maintainer ? `\n\n -- ${e.maintainer}${e.date ? `  ${e.date}` : ""}` : ""}`}
        </pre>
      ))}
    </>
  );
}

/** Proxmox's All Changelogs: the changelog entries of every pending update. */
export function ChangelogsDialog({
  host,
  open,
  onOpenChange,
}: {
  host: HostRef;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation("security");
  const { t: tPBS } = useTranslation("pbs-server");
  const query = useUpdateChangelogs(host, open);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>{t("nodeUpdatePanel.changelogsTitle")}</DialogTitle>
        </DialogHeader>
        {query.data && !query.data.offered ? (
          <p className="text-sm text-muted-foreground">
            {tPBS("admin.updates.changelogsNotOffered")}
          </p>
        ) : query.data && query.data.groups.length > 0 ? (
          <div className="max-h-[65vh] space-y-5 overflow-auto">
            {query.data.groups.map((g) => (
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
 * pveversion -v (a node) or PBS's own window prints them.
 */
export function VersionsDialog({
  host,
  open,
  onOpenChange,
}: {
  host: HostRef;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation("security");
  const { t: tPBS } = useTranslation("pbs-server");
  const query = usePackageVersions(host, open);
  const line = (p: AptPackageVersion) => {
    // PBS's list has no state: a package it could not read is "unknown"
    // (ServerStatus.js), and ExtraInfo says what is running.
    if (host.kind === "pbs") {
      const version =
        p.OldVersion && p.OldVersion !== "unknown"
          ? p.OldVersion
          : tPBS("admin.updates.notCorrectlyInstalled");
      return p.ExtraInfo
        ? `${p.Package}: ${version} (${p.ExtraInfo})`
        : `${p.Package}: ${version}`;
    }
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
