import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChangelogEntries } from "@/components/apt/PackageDialogs";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { HostRef } from "@/lib/host-ref";
import { useInstalledChangelog } from "../api/apt-history-queries";
import { changelogRange } from "../lib/apt-history";
import type { AptHistoryPackage } from "../types/apt-history";

/**
 * A package's Changelog from a transaction (proxmox-widget-toolkit
 * window/PackageChangelog.js): the installed changelog's entries between a
 * From and a To version, opened at the range the change spans and changed
 * with Update. The installed changelog only covers the installed version and
 * older ones.
 */
export function InstalledChangelogDialog({
  host,
  change,
  onClose,
}: {
  host: HostRef;
  change: AptHistoryPackage | null;
  onClose: () => void;
}) {
  return (
    <Dialog
      open={change !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-3xl">
        {change && (
          // A new package opens at its own range, whatever the last one was set to.
          <ChangelogBody
            key={`${change.package}-${change.action}`}
            host={host}
            change={change}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function ChangelogBody({
  host,
  change,
}: {
  host: HostRef;
  change: AptHistoryPackage;
}) {
  const { t } = useTranslation("apt-history");
  const ids = useId();
  const start = changelogRange(change);
  const [since, setSince] = useState(start.since);
  const [to, setTo] = useState(start.to);
  // What is read: the fields as last applied.
  const [applied, setApplied] = useState(start);
  const range = useInstalledChangelog(
    host,
    change.package,
    applied.since,
    applied.to,
    true,
  );
  // The whole changelog, for the versions on offer and to tell a reversed range from an empty one.
  const all = useInstalledChangelog(host, change.package, "", "", true);
  const versions = (all.data ?? []).map((e) => e.version);
  const entries = range.data;
  const reversed = (): boolean => {
    // The list is newest first, so From must sit below To.
    const from = versions.indexOf(applied.since.trim());
    const upTo = versions.indexOf(applied.to.trim());
    return from >= 0 && upTo >= 0 && from <= upTo;
  };
  const unlisted =
    entries !== undefined &&
    entries.length > 0 &&
    applied.to.trim() !== "" &&
    !entries.some((e) => e.version === applied.to.trim());
  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {t("installedChangelog.title", { name: change.package })}
        </DialogTitle>
      </DialogHeader>
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          setApplied({ since: since.trim(), to: to.trim() });
        }}
      >
        <div className="space-y-1">
          <Label htmlFor={`${ids}-since`} className="text-xs">
            {t("installedChangelog.from")}
          </Label>
          <Input
            id={`${ids}-since`}
            list={`${ids}-versions`}
            className="h-8 w-60"
            value={since}
            onChange={(e) => {
              setSince(e.target.value);
            }}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${ids}-to`} className="text-xs">
            {t("installedChangelog.to")}
          </Label>
          <Input
            id={`${ids}-to`}
            list={`${ids}-versions`}
            className="h-8 w-60"
            value={to}
            onChange={(e) => {
              setTo(e.target.value);
            }}
          />
        </div>
        <datalist id={`${ids}-versions`}>
          {versions.map((v) => (
            <option key={v} value={v} />
          ))}
        </datalist>
        <Button type="submit" variant="outline" size="sm">
          {t("installedChangelog.update")}
        </Button>
      </form>
      <div className="max-h-[55vh] space-y-2 overflow-auto">
        {entries && entries.length > 0 ? (
          <>
            {unlisted && (
              <p className="text-xs text-muted-foreground">
                {t("installedChangelog.unlisted", {
                  version: applied.to.trim(),
                })}
              </p>
            )}
            <ChangelogEntries entries={entries} />
          </>
        ) : entries ? (
          <p className="text-sm text-muted-foreground">
            {applied.since.trim() !== "" && reversed()
              ? t("installedChangelog.reversed")
              : t("installedChangelog.empty")}
          </p>
        ) : (
          <QueryStateNotice
            query={range}
            subject={t("installedChangelog.subject")}
            empty={t("installedChangelog.empty")}
            skeletonClassName="h-24 w-full"
          />
        )}
      </div>
    </>
  );
}
