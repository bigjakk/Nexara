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
import type { AptPackageVersion } from "@/types/api";
import { usePackageVersions } from "./apt-queries";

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
