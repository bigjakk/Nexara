import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ListTree } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { describeError } from "@/lib/api-error";
import { StateText } from "./StateText";
import { useBackupJobVolumes } from "../api/backup-queries";

interface BackupJobDetailDialogProps {
  clusterId: string;
  jobId: string;
}

/**
 * Proxmox's Job Detail (dc/BackupJobDetail.js): each guest the job covers with
 * its disks, whether the backup takes each, and Proxmox's reason. Read live
 * while the window is open. Proxmox leaves out a guest the token may not audit.
 */
export function BackupJobDetailDialog({
  clusterId,
  jobId,
}: BackupJobDetailDialogProps) {
  const { t } = useTranslation("backup");
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const volumes = useBackupJobVolumes(clusterId, jobId, open);

  const needle = search.trim().toLowerCase();
  const matches = (...texts: (string | undefined)[]) =>
    needle === "" || texts.some((x) => x?.toLowerCase().includes(needle));

  const message = (body: string) => (
    <TableRow>
      <TableCell colSpan={4} className="text-center text-muted-foreground">
        {body}
      </TableCell>
    </TableRow>
  );
  // Proxmox's backup_reasons_table: its own text for a reason it knows.
  const reasonText = (reason: string | undefined) =>
    reason === undefined
      ? ""
      : t(`jobDetail.reasons.${reason}`, { defaultValue: reason });
  const rows = () => {
    if (volumes.isError) {
      return message(
        t("jobDetail.failed", { error: describeError(volumes.error) }),
      );
    }
    if (volumes.data === undefined) return message(t("jobDetail.loading"));
    if (volumes.data.children.length === 0) return message(t("jobDetail.none"));
    const out = volumes.data.children.flatMap((guest) => {
      const label = `${String(guest.id)}${guest.name ? ` (${guest.name})` : ""}`;
      // The type as the row shows it, so a removed guest is found by what it says.
      const typeText =
        guest.type === "unknown"
          ? t("jobDetail.unknown")
          : guest.type.toUpperCase();
      const disks = (guest.children ?? []).filter((v) =>
        matches(label, typeText, v.id, v.name),
      );
      const guestRow =
        disks.length > 0 || matches(label, typeText) ? (
          <TableRow key={`g${String(guest.id)}`} className="bg-muted/40">
            <TableCell className="font-medium">{label}</TableCell>
            <TableCell>{typeText}</TableCell>
            <TableCell />
            <TableCell />
          </TableRow>
        ) : null;
      if (guestRow === null) return [];
      return [
        guestRow,
        ...disks.map((v) => (
          <TableRow key={`g${String(guest.id)}-${v.id}`}>
            <TableCell className="pl-6">
              <span className="font-mono">{v.id}</span> - {v.name}
            </TableCell>
            <TableCell />
            <TableCell>
              {v.included ? (
                <StateText tone="ok">{t("jobDetail.include")}</StateText>
              ) : (
                <StateText tone="idle">{t("jobDetail.exclude")}</StateText>
              )}
            </TableCell>
            <TableCell>{v.included ? "" : reasonText(v.reason)}</TableCell>
          </TableRow>
        )),
      ];
    });
    return out.length > 0 ? out : message(t("jobDetail.noMatch"));
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) setSearch("");
      }}
    >
      <DialogTrigger asChild>
        <Button variant="ghost" size="sm" title={t("jobDetail.open")}>
          <ListTree className="h-4 w-4" />
        </Button>
      </DialogTrigger>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("jobDetail.title", { id: jobId })}</DialogTitle>
          <DialogDescription>{t("jobDetail.description")}</DialogDescription>
        </DialogHeader>
        <Input
          aria-label={t("jobDetail.search")}
          placeholder={t("jobDetail.search")}
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
          }}
        />
        <div className="max-h-96 overflow-y-auto rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("jobDetail.guest")}</TableHead>
                <TableHead>{t("jobDetail.type")}</TableHead>
                <TableHead>{t("jobDetail.included")}</TableHead>
                <TableHead>{t("jobDetail.reason")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>{rows()}</TableBody>
          </Table>
        </div>
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              setOpen(false);
            }}
          >
            {t("common:close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
