import { DetailField } from "@/components/DetailField";
import { DefGrid, Panel } from "@/components/page/Panel";
import { formatBytes, formatPercent, formatUptime } from "@/lib/format";
import { usePBSNodeStatus } from "../api/backup-queries";
import type { PBSNodeStatus } from "../types/backup";

const usage = (used: number, total: number) =>
  total > 0
    ? `${formatPercent((used / total) * 100)} (${formatBytes(used)} of ${formatBytes(total)})`
    : "-";

/** The kernel as PBS's own Server panel words it: name, release and build date. */
function kernelText(status: PBSNodeStatus): string {
  const kernel = status["current-kernel"];
  if (!kernel) return status.kversion;
  const built = /\((.+)\)\s*$/.exec(kernel.version)?.[1] ?? "unknown";
  return `${kernel.sysname} ${kernel.release} (${built})`;
}

function bootText(status: PBSNodeStatus): string | undefined {
  const boot = status["boot-info"];
  if (!boot) return undefined;
  if (boot.mode === "legacy-bios") return "Legacy BIOS";
  if (boot.mode === "efi") {
    return `EFI${boot.secureboot ? " (Secure Boot)" : ""}`;
  }
  return "Unknown";
}

/**
 * The Proxmox Backup Server's own host, with the labels its Dashboard uses.
 * PBS answers this only to a token with Sys.Audit on /system/status, so a
 * server that refuses says what the token lacks rather than showing nothing.
 */
export function PBSServerSummary({ pbsId }: { pbsId: string }) {
  const { data } = usePBSNodeStatus(pbsId);
  if (!data) return null;

  if (data.status === null) {
    return (
      <Panel title="Server">
        <p className="text-sm text-muted-foreground">
          PBS needs Sys.Audit on /system/status for this token to show server
          status.
        </p>
      </Panel>
    );
  }

  const s = data.status;
  const boot = bootText(s);
  const cpuCount = s.cpuinfo.cpus;
  return (
    <Panel title="Server" aside={`Uptime: ${formatUptime(s.uptime)}`}>
      <DefGrid>
        <DetailField label="CPU usage">
          {formatPercent(s.cpu * 100)} of {cpuCount}{" "}
          {cpuCount === 1 ? "CPU" : "CPUs"}
        </DetailField>
        <DetailField label="IO delay">
          {formatPercent(s.wait * 100)}
        </DetailField>
        <DetailField label="RAM usage">
          {usage(s.memory.used, s.memory.total)}
        </DetailField>
        <DetailField label="Load average">
          {s.loadavg.map((n) => n.toFixed(2)).join(" / ")}
        </DetailField>
        <DetailField label="HD space (root)">
          {usage(s.root.used, s.root.total)}
        </DetailField>
        <DetailField label="SWAP usage">
          {usage(s.swap.used, s.swap.total)}
        </DetailField>
        <DetailField label="CPU(s)">
          {`${String(cpuCount)} x ${s.cpuinfo.model} (${String(s.cpuinfo.sockets)} ${s.cpuinfo.sockets > 1 ? "Sockets" : "Socket"})`}
        </DetailField>
        <DetailField label="Kernel version">{kernelText(s)}</DetailField>
        {boot !== undefined && (
          <DetailField label="Boot mode">{boot}</DetailField>
        )}
        <DetailField label="Certificate fingerprint" variant="mono">
          <span className="break-all">{s.info.fingerprint}</span>
        </DetailField>
      </DefGrid>
    </Panel>
  );
}
