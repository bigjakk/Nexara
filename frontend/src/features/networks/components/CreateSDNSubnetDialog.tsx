import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Eye, Pencil, Plus, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import { Skeleton } from "@/components/ui/skeleton";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { describeError } from "@/lib/api-error";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import {
  isStaleSDNSave,
  useCreateSDNSubnet,
  useSDNSubnet,
  useUpdateSDNSubnet,
} from "../api/network-queries";
import { sdnUpdateBody, serializeRange, subnetCIDR } from "../lib/sdn-edit";
import type {
  CreateSDNSubnetRequest,
  SDNSubnet,
  UpdateSDNSubnetRequest,
} from "../types/network";
import { SDNStaleNotice } from "./SDNStaleNotice";

interface RangeRow {
  start: string;
  end: string;
}

/** The ranges Proxmox read back, as the update takes them. */
const openedRanges = (subnet: SDNSubnet): string[] =>
  (Array.isArray(subnet["dhcp-range"]) ? subnet["dhcp-range"] : []).map((r) =>
    serializeRange(r["start-address"], r["end-address"]),
  );

interface CreateSDNSubnetDialogProps {
  clusterId: string;
  vnet: string;
  /** The subnet's row: Edit reads the subnet afresh and fills from that read. */
  initialData?: SDNSubnet;
  /** With initialData: show the subnet without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
  /** The row is deleted but not applied: there is nothing left to open. */
  disabled?: boolean;
}

export function CreateSDNSubnetDialog({
  clusterId,
  vnet,
  initialData,
  readOnly = false,
  disabled = false,
}: CreateSDNSubnetDialogProps) {
  const [open, setOpen] = useState(false);
  const isEdit = initialData !== undefined;
  const close = () => {
    setOpen(false);
  };
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        {isEdit ? (
          <Button
            aria-label={`${readOnly ? "View" : "Edit"} Subnet ${initialData.subnet}`}
            variant="ghost"
            size="icon"
            className="h-8 w-8 text-muted-foreground"
            disabled={disabled}
          >
            {readOnly ? (
              <Eye className="h-4 w-4" />
            ) : (
              <Pencil className="h-4 w-4" />
            )}
          </Button>
        ) : (
          <Button variant="outline" size="sm">
            <Plus className="h-4 w-4" />
            Add subnet
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {readOnly
              ? "View subnet"
              : isEdit
                ? "Edit subnet"
                : `Add subnet to ${vnet}`}
          </DialogTitle>
        </DialogHeader>
        {isEdit ? (
          <EditSubnet
            clusterId={clusterId}
            vnet={vnet}
            subnet={initialData.subnet}
            readOnly={readOnly}
            onClose={close}
          />
        ) : (
          <SubnetForm clusterId={clusterId} vnet={vnet} onClose={close} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditSubnet({
  clusterId,
  vnet,
  subnet,
  readOnly,
  onClose,
}: {
  clusterId: string;
  vnet: string;
  subnet: string;
  readOnly: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation("networks");
  const query = useSDNSubnet(clusterId, vnet, subnet);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <>
        <p className="text-sm text-destructive">{t("sdnEdit.readFailed")}</p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={() => {
              void query.refetch();
            }}
          >
            {t("common:refresh")}
          </Button>
        </DialogFooter>
      </>
    ) : (
      <Skeleton className="h-40" />
    );
  }
  return (
    <SubnetForm
      key={generation}
      clusterId={clusterId}
      vnet={vnet}
      opened={opened}
      readOnly={readOnly}
      reload={reload}
      onClose={onClose}
    />
  );
}

interface SubnetFormProps {
  clusterId: string;
  vnet: string;
  opened?: SDNSubnet;
  readOnly?: boolean;
  reload?: () => Promise<boolean>;
  onClose: () => void;
}

/** Proxmox's subnet editor (www/manager6/sdn/SubnetEdit.js). */
function SubnetForm({
  clusterId,
  vnet,
  opened,
  readOnly = false,
  reload,
  onClose,
}: SubnetFormProps) {
  const { t } = useTranslation("networks");
  const creating = opened === undefined;
  const [subnet, setSubnet] = useState(opened ? subnetCIDR(opened) : "");
  const [gateway, setGateway] = useState(opened?.gateway ?? "");
  const [snat, setSnat] = useState(Boolean(opened?.snat));
  const [prefix, setPrefix] = useState(opened?.dnszoneprefix ?? "");
  const [ranges, setRanges] = useState<RangeRow[]>(
    (opened && Array.isArray(opened["dhcp-range"])
      ? opened["dhcp-range"]
      : []
    ).map((r) => ({ start: r["start-address"], end: r["end-address"] })),
  );
  const [dhcpDnsServer, setDhcpDnsServer] = useState(
    opened?.["dhcp-dns-server"] ?? "",
  );
  const [stale, setStale] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");

  const create = useCreateSDNSubnet(clusterId, vnet);
  const update = useUpdateSDNSubnet(clusterId, vnet);
  const settle = useSaveOutcome();
  const { data: cluster } = useCluster(clusterId);
  const pveVersion = cluster?.pve_version ?? "";
  const pending = create.isPending || update.isPending || reloading;

  // A row with both addresses is a range; one with a single address blocks the save.
  const rangeStrings = ranges
    .filter((r) => r.start && r.end)
    .map((r) => serializeRange(r.start, r.end));
  const incompleteRange = ranges.some(
    (r) => Boolean(r.start) !== Boolean(r.end),
  );
  const setRange = (i: number, patch: Partial<RangeRow>) => {
    setRanges((rows) => rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  };

  const onSave = () => {
    if (!subnet || incompleteRange) return;
    setError("");
    const onError = (err: unknown) => {
      if (isStaleSDNSave(err)) setStale(true);
      else setError(describeError(err) || t("sdnEdit.saveFailed"));
    };
    if (opened === undefined) {
      const params: CreateSDNSubnetRequest = { subnet, type: "subnet" };
      if (gateway) params.gateway = gateway;
      if (snat) params.snat = 1;
      if (prefix) params.dnszoneprefix = prefix;
      if (rangeStrings.length > 0) params["dhcp-range"] = rangeStrings;
      if (dhcpDnsServer) params["dhcp-dns-server"] = dhcpDnsServer;
      settle(create.mutateAsync(params), {
        action: t("sdnSubnetActions.creating", { subnet }),
        onSuccess: onClose,
        onError,
      });
      return;
    }
    const params = sdnUpdateBody<UpdateSDNSubnetRequest>(
      {
        gateway: opened.gateway,
        snat: opened.snat,
        dnszoneprefix: opened.dnszoneprefix,
        "dhcp-range": openedRanges(opened),
        "dhcp-dns-server": opened["dhcp-dns-server"],
      },
      {
        gateway,
        snat: snat ? 1 : 0,
        dnszoneprefix: prefix,
        "dhcp-range": rangeStrings,
        "dhcp-dns-server": dhcpDnsServer,
      },
      {},
      pveVersion,
    );
    if (opened.digest) params.digest = opened.digest;
    settle(update.mutateAsync({ subnet: opened.subnet, params }), {
      action: t("sdnSubnetActions.saving", { subnet: opened.subnet }),
      onSuccess: onClose,
      onError,
    });
  };

  const onReload = () => {
    if (reload === undefined) return;
    setError("");
    setReloading(true);
    void reload().then((ok) => {
      setReloading(false);
      if (ok) setStale(false);
      else setError(t("sdnEdit.readFailed"));
    });
  };

  return (
    <div className="space-y-4">
      <fieldset disabled={readOnly} className="min-w-0 space-y-4">
        <div className="space-y-2">
          <Label htmlFor="subnet-cidr">Subnet</Label>
          <Input
            id="subnet-cidr"
            placeholder="192.0.2.0/24"
            value={subnet}
            onChange={(e) => {
              setSubnet(e.target.value);
            }}
            disabled={!creating}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="subnet-gateway">Gateway (optional)</Label>
          <Input
            id="subnet-gateway"
            placeholder="192.0.2.1"
            value={gateway}
            onChange={(e) => {
              setGateway(e.target.value);
            }}
          />
        </div>
        <div className="flex items-center gap-2">
          <Checkbox
            id="snat"
            checked={snat}
            onCheckedChange={(checked) => {
              setSnat(checked === true);
            }}
          />
          <Label htmlFor="snat">Enable SNAT</Label>
        </div>
        <div className="space-y-2">
          <Label htmlFor="subnet-dnszoneprefix">
            {t("sdnSubnetDialog.dnsZonePrefix")}
          </Label>
          <Input
            id="subnet-dnszoneprefix"
            placeholder="adm"
            value={prefix}
            onChange={(e) => {
              setPrefix(e.target.value);
            }}
          />
        </div>
        <div className="space-y-2">
          <Label>DHCP ranges (optional)</Label>
          {ranges.map((r, i) => (
            <div key={i} className="flex items-center gap-2">
              <Input
                aria-label={`Range ${String(i + 1)} start`}
                placeholder="192.0.2.50"
                value={r.start}
                onChange={(e) => {
                  setRange(i, { start: e.target.value });
                }}
              />
              <Input
                aria-label={`Range ${String(i + 1)} end`}
                placeholder="192.0.2.200"
                value={r.end}
                onChange={(e) => {
                  setRange(i, { end: e.target.value });
                }}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="h-8 w-8 shrink-0"
                aria-label={`Remove range ${String(i + 1)}`}
                onClick={() => {
                  setRanges((rows) => rows.filter((_, j) => j !== i));
                }}
              >
                <X className="h-4 w-4" />
              </Button>
            </div>
          ))}
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setRanges((rows) => [...rows, { start: "", end: "" }]);
            }}
          >
            <Plus className="h-4 w-4" />
            Add range
          </Button>
        </div>
        <div className="space-y-2">
          <Label htmlFor="subnet-dhcp-dns">DHCP DNS server (optional)</Label>
          <Input
            id="subnet-dhcp-dns"
            placeholder="192.0.2.53"
            value={dhcpDnsServer}
            onChange={(e) => {
              setDhcpDnsServer(e.target.value);
            }}
          />
        </div>
      </fieldset>
      <SDNStaleNotice stale={stale} pending={pending} onReload={onReload} />
      {error && <p className="text-sm text-destructive">{error}</p>}
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={onClose}>
          {readOnly ? "Close" : "Cancel"}
        </Button>
        {!readOnly && (
          <Button
            onClick={onSave}
            disabled={pending || stale || !subnet || incompleteRange}
          >
            {creating ? "Create" : "Save"}
          </Button>
        )}
      </div>
    </div>
  );
}
