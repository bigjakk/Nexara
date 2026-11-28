import { Fragment, useId, useState } from "react";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import type { AptPackage } from "@/types/api";

interface PackagePreviewTableProps {
  packages: AptPackage[];
  /** Packages the job holds back (its package_excludes), marked as such. */
  heldBack?: readonly string[] | undefined;
  /** Offers each row's Changelog; omitted, there is none. */
  onChangelog?: ((pkg: AptPackage) => void) | undefined;
}

/**
 * The packages by origin, as Proxmox's Updates grid groups them (widget-toolkit
 * node/APT.js, groupField Origin): the origins by name, each keeping the order
 * its packages came in.
 */
function byOrigin(packages: AptPackage[]): [string, AptPackage[]][] {
  const groups = new Map<string, AptPackage[]>();
  for (const pkg of packages) {
    // A package list stored before Origin was kept has none.
    const origin = pkg.Origin || "";
    groups.set(origin, [...(groups.get(origin) ?? []), pkg]);
  }
  return [...groups].sort(([a], [b]) => a.localeCompare(b));
}

export function PackagePreviewTable({
  packages,
  heldBack = [],
  onChangelog,
}: PackagePreviewTableProps) {
  const { t } = useTranslation("security");
  const detailsId = useId();
  // Proxmox's "Show details": each package's long description under it.
  const [details, setDetails] = useState(false);
  if (packages.length === 0) {
    return (
      <p className="py-4 text-center text-sm text-muted-foreground">
        No pending updates
      </p>
    );
  }
  const columns = onChangelog ? 6 : 5;

  return (
    <div>
      <div className="flex items-center justify-end gap-2 px-[18px] pb-2">
        <Checkbox
          id={detailsId}
          checked={details}
          onCheckedChange={(checked) => {
            setDetails(checked === true);
          }}
        />
        <Label htmlFor={detailsId} className="font-normal">
          {t("packageShowDetails")}
        </Label>
      </div>
      <div className="max-h-64 overflow-auto">
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead>Package</TableHead>
              <TableHead>Current</TableHead>
              <TableHead>Available</TableHead>
              <TableHead>Priority</TableHead>
              <TableHead>{t("packageDescription")}</TableHead>
              {onChangelog && (
                <TableHead className="w-0">
                  <span className="sr-only">
                    {t("nodeUpdatePanel.actions")}
                  </span>
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {byOrigin(packages).map(([origin, group]) => (
              <Fragment key={origin}>
                <TableRow className="hover:bg-transparent">
                  <TableCell
                    colSpan={columns}
                    className="bg-foreground/[0.03] py-1 text-xs font-medium text-muted-foreground"
                  >
                    {t("packageOrigin", {
                      origin: origin || "—",
                      count: group.length,
                    })}
                  </TableCell>
                </TableRow>
                {group.map((pkg) => (
                  <Fragment key={`${pkg.Package}-${pkg.Version}`}>
                    <TableRow>
                      <TableCell className="py-1.5 font-mono text-xs">
                        {pkg.Package}
                        {heldBack.includes(pkg.Package) && (
                          <span className="ml-2 rounded-[5px] bg-foreground/[0.07] px-1.5 py-0.5 font-sans text-[11.5px] text-muted-foreground">
                            {t("packageHeldBack")}
                          </span>
                        )}
                      </TableCell>
                      <TableCell className="py-1.5 text-xs text-muted-foreground">
                        {pkg.OldVersion}
                      </TableCell>
                      <TableCell className="py-1.5 text-xs">
                        {pkg.Version}
                      </TableCell>
                      <TableCell className="py-1.5 text-xs text-muted-foreground">
                        {pkg.Priority}
                      </TableCell>
                      <TableCell className="py-1.5 text-xs text-muted-foreground">
                        {pkg.Title}
                      </TableCell>
                      {onChangelog && (
                        <TableCell className="py-1 text-right">
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7"
                            aria-label={t("nodeUpdatePanel.changelogOf", {
                              name: pkg.Package,
                            })}
                            onClick={() => {
                              onChangelog(pkg);
                            }}
                          >
                            {t("nodeUpdatePanel.changelog")}
                          </Button>
                        </TableCell>
                      )}
                    </TableRow>
                    {details && pkg.Description && (
                      <TableRow className="hover:bg-transparent">
                        <TableCell
                          colSpan={columns}
                          className="whitespace-pre-wrap py-1.5 text-xs text-muted-foreground"
                        >
                          {pkg.Description}
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                ))}
              </Fragment>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  );
}
