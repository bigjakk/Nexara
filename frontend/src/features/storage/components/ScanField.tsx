import { useEffect, useMemo, useState } from "react";
import { Check, ChevronsUpDown, Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import { cn } from "@/lib/utils";
import { SCAN_TARGET_FIELDS, useStorageScan } from "../api/storage-queries";
import type { ScanKind } from "../types/storage";

/** Pause after the last keystroke before a scan fires. */
export const SCAN_DEBOUNCE_MS = 600;

/** What the user is asked to supply before a scan can run, per kind. */
const NEEDS: Record<ScanKind, { fields: string[]; hint: string }> = {
  nfs: { fields: ["server"], hint: "Enter the server to list its exports." },
  cifs: {
    fields: ["server"],
    hint: "Enter the server and, if it needs one, a login, then scan.",
  },
  lvm: { fields: [], hint: "" },
  lvmthin: { fields: ["vgname"], hint: "Enter the volume group first." },
  zfs: { fields: [], hint: "" },
};

/** Kinds that carry a password: scanned on a click, never as the form is typed. */
const ON_REQUEST: ReadonlySet<ScanKind> = new Set(["cifs"]);
/** Kinds that read the node itself, not a server: they offer a Scan node. */
const LOCAL: ReadonlySet<ScanKind> = new Set(["lvm", "lvmthin", "zfs"]);

const NOUN: Record<ScanKind, string> = {
  nfs: "export",
  cifs: "share",
  lvm: "volume group",
  lvmthin: "thin pool",
  zfs: "pool",
};

interface ScanFieldProps {
  id: string;
  clusterId: string;
  kind: ScanKind;
  /** The form's values: the scan reads the fields it needs from here. */
  params: Record<string, string>;
  /** The form's Nodes restriction; its first node is the default Scan node. */
  restrictNodes: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string | undefined;
}

/**
 * A picker over what a node can see (Proxmox's scan calls), as the PVE GUI's
 * export, share, volume group, thin pool and pool dropdowns. What was typed is
 * always kept: a server that refuses a scan is still a usable storage, as in
 * Proxmox's `notFoundIsValid`. The local scans run on a Scan node: the first of
 * Nodes, else the first online one.
 */
export function ScanField({
  id,
  clusterId,
  kind,
  params,
  restrictNodes,
  value,
  onChange,
  placeholder,
}: ScanFieldProps) {
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [pickedNode, setPickedNode] = useState("");
  const { data: clusterNodes } = useClusterNodes(clusterId);

  const nodeNames = useMemo(
    () => (clusterNodes ?? []).map((n) => n.name),
    [clusterNodes],
  );
  const defaultNode = useMemo(() => {
    const wanted = restrictNodes
      .split(",")
      .map((n) => n.trim())
      .find((n) => nodeNames.includes(n));
    return (
      wanted ??
      (clusterNodes ?? []).find((n) => n.status === "online")?.name ??
      nodeNames[0] ??
      ""
    );
  }, [restrictNodes, clusterNodes, nodeNames]);
  const node = nodeNames.includes(pickedNode) ? pickedNode : defaultNode;

  // What the scan is about, minus the password (see useStorageScan).
  const targetKey = JSON.stringify(
    SCAN_TARGET_FIELDS[kind].map((k) => (params[k] ?? "").trim()),
  );
  const ready =
    node !== "" &&
    NEEDS[kind].fields.every((f) => (params[f] ?? "").trim() !== "");

  // Typed-out targets are scanned, not each keystroke of one.
  const [settledKey, setSettledKey] = useState(targetKey);
  useEffect(() => {
    const timer = setTimeout(() => {
      setSettledKey(targetKey);
    }, SCAN_DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [targetKey]);

  // A password-bearing scan runs on a click only (see useStorageScan).
  const onRequest = ON_REQUEST.has(kind);
  const scan = useStorageScan(
    clusterId,
    kind,
    params,
    node,
    ready && settledKey === targetKey,
    onRequest,
  );
  const options = useMemo(() => scan.data ?? [], [scan.data]);

  const trimmedSearch = search.trim();
  const showManualEntry =
    trimmedSearch !== "" && !options.some((o) => o.value === trimmedSearch);

  function select(next: string) {
    onChange(next);
    setSearch("");
    setOpen(false);
  }

  function runScan() {
    void scan.refetch();
  }

  const noun = NOUN[kind];
  return (
    <div className="space-y-1.5">
      <div className="flex gap-2">
        <Popover
          open={open}
          onOpenChange={(next) => {
            setOpen(next);
            if (!next) setSearch("");
          }}
        >
          <PopoverTrigger asChild>
            <Button
              id={id}
              variant="outline"
              role="combobox"
              aria-expanded={open}
              className="min-w-0 flex-1 justify-between font-normal"
            >
              <span
                className={cn(
                  "truncate",
                  value === "" && "text-muted-foreground",
                )}
              >
                {value === ""
                  ? (placeholder ?? `Select or enter a ${noun}`)
                  : value}
              </span>
              <ChevronsUpDown className="ml-2 h-4 w-4 shrink-0 opacity-50" />
            </Button>
          </PopoverTrigger>
          <PopoverContent
            className="w-(--radix-popover-trigger-width) p-0"
            align="start"
          >
            <Command shouldFilter>
              <CommandInput
                placeholder={`Search or type a ${noun}...`}
                value={search}
                onValueChange={setSearch}
              />
              <CommandList>
                <CommandEmpty>
                  {scan.isFetching ? "Scanning..." : `No ${noun} found`}
                </CommandEmpty>
                {options.length > 0 && (
                  <CommandGroup heading="Found">
                    {options.map((o) => (
                      <CommandItem
                        key={o.value}
                        value={o.value}
                        onSelect={() => {
                          select(o.value);
                        }}
                      >
                        <Check
                          className={cn(
                            "mr-2 h-4 w-4 shrink-0",
                            value === o.value ? "opacity-100" : "opacity-0",
                          )}
                        />
                        <span className="truncate font-mono text-xs">
                          {o.value}
                        </span>
                        {o.detail !== "" && (
                          <span className="ml-2 truncate text-xs text-muted-foreground">
                            {o.detail}
                          </span>
                        )}
                      </CommandItem>
                    ))}
                  </CommandGroup>
                )}
                {showManualEntry && (
                  <CommandGroup heading="Manual entry">
                    <CommandItem
                      value={trimmedSearch}
                      onSelect={() => {
                        select(trimmedSearch);
                      }}
                    >
                      <Check className="mr-2 h-4 w-4 shrink-0 opacity-0" />
                      <span className="truncate">
                        Use &quot;
                        <span className="font-mono text-xs">
                          {trimmedSearch}
                        </span>
                        &quot;
                      </span>
                    </CommandItem>
                  </CommandGroup>
                )}
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
        <Button
          type="button"
          variant="outline"
          size={onRequest ? "default" : "icon"}
          title={`Scan for ${noun}s`}
          aria-label={`Scan for ${noun}s`}
          disabled={!ready || scan.isFetching}
          onClick={runScan}
        >
          {scan.isFetching ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : onRequest ? (
            "Scan"
          ) : (
            <RefreshCw className="h-4 w-4" />
          )}
        </Button>
      </div>
      {LOCAL.has(kind) && nodeNames.length > 0 && (
        <div className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground">Scan node</span>
          <Select value={node} onValueChange={setPickedNode}>
            <SelectTrigger className="h-7 w-40 text-xs" aria-label="Scan node">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {nodeNames.map((n) => (
                <SelectItem key={n} value={n}>
                  {n}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}
      <ScanStatus
        ready={ready}
        hint={NEEDS[kind].hint}
        noun={noun}
        isFetching={scan.isFetching}
        error={scan.error}
        count={options.length}
        hasResult={scan.data !== undefined}
      />
    </div>
  );
}

interface ScanStatusProps {
  ready: boolean;
  hint: string;
  noun: string;
  isFetching: boolean;
  error: unknown;
  count: number;
  hasResult: boolean;
}

function ScanStatus({
  ready,
  hint,
  noun,
  isFetching,
  error,
  count,
  hasResult,
}: ScanStatusProps) {
  if (isFetching) {
    return (
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
        <Loader2 className="h-3 w-3 animate-spin" />
        Scanning...
      </p>
    );
  }
  if (error) {
    return (
      <p className="text-xs text-amber-500">
        Scan failed ({error instanceof Error ? error.message : "unknown error"}
        ). Enter the {noun} manually.
      </p>
    );
  }
  if (hasResult) {
    return (
      <p
        className={cn(
          "text-xs",
          count === 0 ? "text-amber-500" : "text-muted-foreground",
        )}
      >
        {count === 0
          ? `Nothing found. Enter the ${noun} manually.`
          : `${String(count)} found.`}
      </p>
    );
  }
  return !ready && hint !== "" ? (
    <p className="text-xs text-muted-foreground">{hint}</p>
  ) : null;
}
