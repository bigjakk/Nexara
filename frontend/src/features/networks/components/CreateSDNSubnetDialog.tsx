import { useState, useEffect } from "react";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import { Eye, Plus, Pencil, X } from "lucide-react";
import { useCreateSDNSubnet, useUpdateSDNSubnet } from "../api/network-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { sdnUpdateBody, serializeRange } from "../lib/sdn-edit";
import type {
  SDNSubnet,
  CreateSDNSubnetRequest,
  UpdateSDNSubnetRequest,
} from "../types/network";
import { useTranslation } from "react-i18next";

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
  initialData?: SDNSubnet;
  /** With initialData: show the subnet without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
}

export function CreateSDNSubnetDialog({
  clusterId,
  vnet,
  initialData,
  readOnly = false,
}: CreateSDNSubnetDialogProps) {
  const { t } = useTranslation("networks");
  const isEdit = initialData !== undefined;
  const [open, setOpen] = useState(false);
  const [subnet, setSubnet] = useState("");
  const [gateway, setGateway] = useState("");
  const [snat, setSnat] = useState(false);
  const [ranges, setRanges] = useState<RangeRow[]>([]);
  const [dhcpDnsServer, setDhcpDnsServer] = useState("");

  const create = useCreateSDNSubnet(clusterId, vnet);
  const settle = useSaveOutcome(open);
  const update = useUpdateSDNSubnet(clusterId, vnet);
  const { data: cluster } = useCluster(open ? clusterId : "");
  const pveVersion = cluster?.pve_version ?? "";
  const mutation = isEdit ? update : create;
  const errorMessage =
    mutation.error instanceof Error ? mutation.error.message : "";

  useEffect(() => {
    if (open && initialData) {
      setSubnet(initialData.subnet);
      setGateway(initialData.gateway ?? "");
      setSnat(initialData.snat === 1);
      setRanges(
        (Array.isArray(initialData["dhcp-range"])
          ? initialData["dhcp-range"]
          : []
        ).map((r) => ({ start: r["start-address"], end: r["end-address"] })),
      );
      setDhcpDnsServer(initialData["dhcp-dns-server"] ?? "");
    }
    if (open && !initialData) {
      setSubnet("");
      setGateway("");
      setSnat(false);
      setRanges([]);
      setDhcpDnsServer("");
    }
  }, [open, initialData]);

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

  const handleSubmit = () => {
    if (!subnet || incompleteRange) return;
    const params: CreateSDNSubnetRequest = { subnet, type: "subnet" };
    if (gateway) params.gateway = gateway;
    if (snat) params.snat = 1;
    if (rangeStrings.length > 0) params["dhcp-range"] = rangeStrings;
    if (dhcpDnsServer) params["dhcp-dns-server"] = dhcpDnsServer;

    if (isEdit) {
      const updateParams = sdnUpdateBody<UpdateSDNSubnetRequest>(
        {
          gateway: initialData.gateway,
          snat: initialData.snat,
          "dhcp-range": openedRanges(initialData),
          "dhcp-dns-server": initialData["dhcp-dns-server"],
        },
        {
          gateway,
          snat: snat ? 1 : 0,
          "dhcp-range": rangeStrings,
          "dhcp-dns-server": dhcpDnsServer,
        },
        {},
        pveVersion,
      );
      settle(
        update.mutateAsync({
          subnet: initialData.subnet,
          params: updateParams,
        }),
        {
          action: t("sdnSubnetActions.saving", { subnet: initialData.subnet }),
          onSuccess: () => {
            setOpen(false);
          },
          onError: () => undefined, // shown below from the mutation's state
        },
      );
    } else {
      settle(create.mutateAsync(params), {
        action: t("sdnSubnetActions.creating", { subnet }),
        onSuccess: () => {
          setOpen(false);
        },
        onError: () => undefined, // shown below from the mutation's state
      });
    }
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
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {readOnly
              ? "View subnet"
              : isEdit
                ? "Edit subnet"
                : `Add subnet to ${vnet}`}
          </DialogTitle>
        </DialogHeader>
        <fieldset disabled={readOnly} className="min-w-0 space-y-4">
          <div className="space-y-2">
            <Label>Subnet CIDR</Label>
            <Input
              placeholder="10.0.0.0/24"
              value={subnet}
              onChange={(e) => {
                setSubnet(e.target.value);
              }}
              disabled={isEdit}
            />
          </div>
          <div className="space-y-2">
            <Label>Gateway (optional)</Label>
            <Input
              placeholder="10.0.0.1"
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
            <Label>DHCP ranges (optional)</Label>
            {ranges.map((r, i) => (
              <div key={i} className="flex items-center gap-2">
                <Input
                  aria-label={`Range ${String(i + 1)} start`}
                  placeholder="10.0.0.50"
                  value={r.start}
                  onChange={(e) => {
                    setRange(i, { start: e.target.value });
                  }}
                />
                <Input
                  aria-label={`Range ${String(i + 1)} end`}
                  placeholder="10.0.0.200"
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
            <Label>DHCP DNS server (optional)</Label>
            <Input
              placeholder="8.8.8.8"
              value={dhcpDnsServer}
              onChange={(e) => {
                setDhcpDnsServer(e.target.value);
              }}
            />
          </div>
        </fieldset>
        {errorMessage && (
          <p className="text-sm text-destructive">{errorMessage}</p>
        )}
        <div className="flex justify-end gap-2">
          <Button
            variant="outline"
            onClick={() => {
              setOpen(false);
            }}
          >
            {readOnly ? "Close" : "Cancel"}
          </Button>
          {!readOnly && (
            <Button
              onClick={handleSubmit}
              disabled={mutation.isPending || !subnet || incompleteRange}
            >
              {isEdit ? "Save" : "Create"}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
