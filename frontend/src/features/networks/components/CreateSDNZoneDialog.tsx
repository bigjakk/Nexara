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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";
import { Eye, Plus, Pencil } from "lucide-react";
import { useCreateSDNZone, useUpdateSDNZone } from "../api/network-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { sdnUpdateBody } from "../lib/sdn-edit";
import type {
  SDNZone,
  CreateSDNZoneRequest,
  UpdateSDNZoneRequest,
} from "../types/network";
import { useTranslation } from "react-i18next";

interface CreateSDNZoneDialogProps {
  clusterId: string;
  initialData?: SDNZone;
  /** With initialData: show the zone without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
}

const ZONE_TYPES = ["simple", "vlan", "qinq", "vxlan", "evpn"] as const;

export function CreateSDNZoneDialog({
  clusterId,
  initialData,
  readOnly = false,
}: CreateSDNZoneDialogProps) {
  const { t } = useTranslation("networks");
  const isEdit = initialData !== undefined;
  const [open, setOpen] = useState(false);
  const [zone, setZone] = useState("");
  const [type, setType] = useState<string>("simple");
  const [bridge, setBridge] = useState("");
  const [tag, setTag] = useState("");
  const [peers, setPeers] = useState("");
  const [mtu, setMtu] = useState("");
  const [nodes, setNodes] = useState("");
  const [ipam, setIpam] = useState("");
  const [dns, setDns] = useState("");
  const [reversedns, setReversedns] = useState("");
  const [dnszone, setDnszone] = useState("");
  const [controller, setController] = useState("");
  const [vrfVxlan, setVrfVxlan] = useState("");
  const [exitnodes, setExitnodes] = useState("");
  const [mac, setMac] = useState("");
  const [advertiseSubnets, setAdvertiseSubnets] = useState(false);
  const [disableArpNdSuppression, setDisableArpNdSuppression] = useState(false);

  const create = useCreateSDNZone(clusterId);
  const settle = useSaveOutcome(open);
  const update = useUpdateSDNZone(clusterId);
  const { data: cluster } = useCluster(open ? clusterId : "");
  const pveVersion = cluster?.pve_version ?? "";
  const mutation = isEdit ? update : create;
  const errorMessage =
    mutation.error instanceof Error ? mutation.error.message : "";

  useEffect(() => {
    if (open && initialData) {
      setZone(initialData.zone);
      setType(initialData.type);
      setBridge(initialData.bridge ?? "");
      setTag(initialData.tag ? String(initialData.tag) : "");
      setPeers(initialData.peers ?? "");
      setMtu(initialData.mtu ? String(initialData.mtu) : "");
      setNodes(initialData.nodes ?? "");
      setIpam(initialData.ipam ?? "");
      setDns(initialData.dns ?? "");
      setReversedns(initialData.reversedns ?? "");
      setDnszone(initialData.dnszone ?? "");
      setController(initialData.controller ?? "");
      setVrfVxlan(
        initialData["vrf-vxlan"] ? String(initialData["vrf-vxlan"]) : "",
      );
      setExitnodes(initialData.exitnodes ?? "");
      setMac(initialData.mac ?? "");
      setAdvertiseSubnets(initialData["advertise-subnets"] === 1);
      setDisableArpNdSuppression(
        initialData["disable-arp-nd-suppression"] === 1,
      );
    }
    if (open && !initialData) {
      setZone("");
      setType("simple");
      setBridge("");
      setTag("");
      setPeers("");
      setMtu("");
      setNodes("");
      setIpam("");
      setDns("");
      setReversedns("");
      setDnszone("");
      setController("");
      setVrfVxlan("");
      setExitnodes("");
      setMac("");
      setAdvertiseSubnets(false);
      setDisableArpNdSuppression(false);
    }
  }, [open, initialData]);

  const handleSubmit = () => {
    if (!zone || !type) return;
    const params: CreateSDNZoneRequest = {
      zone,
      type,
      ...(bridge ? { bridge } : {}),
      ...(tag ? { tag: Number(tag) } : {}),
      ...(peers ? { peers } : {}),
      ...(mtu ? { mtu: Number(mtu) } : {}),
      ...(nodes ? { nodes } : {}),
      ...(ipam ? { ipam } : {}),
      ...(dns ? { dns } : {}),
      ...(reversedns ? { reversedns } : {}),
      ...(dnszone ? { dnszone } : {}),
      ...(controller ? { controller } : {}),
      ...(vrfVxlan ? { "vrf-vxlan": Number(vrfVxlan) } : {}),
      ...(exitnodes ? { exitnodes } : {}),
      ...(mac ? { mac } : {}),
      ...(advertiseSubnets ? { "advertise-subnets": 1 } : {}),
      ...(disableArpNdSuppression ? { "disable-arp-nd-suppression": 1 } : {}),
    };

    if (isEdit) {
      const updateParams = sdnUpdateBody<UpdateSDNZoneRequest>(
        {
          bridge: initialData.bridge,
          tag: initialData.tag,
          peers: initialData.peers,
          mtu: initialData.mtu,
          nodes: initialData.nodes,
          ipam: initialData.ipam,
          dns: initialData.dns,
          reversedns: initialData.reversedns,
          dnszone: initialData.dnszone,
          controller: initialData.controller,
          "vrf-vxlan": initialData["vrf-vxlan"],
          exitnodes: initialData.exitnodes,
          mac: initialData.mac,
          "advertise-subnets": initialData["advertise-subnets"],
          "disable-arp-nd-suppression":
            initialData["disable-arp-nd-suppression"],
        },
        {
          bridge,
          tag: Number(tag),
          peers,
          mtu: Number(mtu),
          nodes,
          ipam,
          dns,
          reversedns,
          dnszone,
          controller,
          "vrf-vxlan": Number(vrfVxlan),
          exitnodes,
          mac,
          "advertise-subnets": advertiseSubnets ? 1 : 0,
          "disable-arp-nd-suppression": disableArpNdSuppression ? 1 : 0,
        },
        {},
        pveVersion,
      );
      settle(
        update.mutateAsync({ zone: initialData.zone, params: updateParams }),
        {
          action: t("sdnZoneActions.saving", { zone: initialData.zone }),
          onSuccess: () => {
            setOpen(false);
          },
          onError: () => undefined, // shown below from the mutation's state
        },
      );
    } else {
      settle(create.mutateAsync(params), {
        action: t("sdnZoneActions.creating", { zone }),
        onSuccess: () => {
          setOpen(false);
        },
        onError: () => undefined, // shown below from the mutation's state
      });
    }
  };

  const showBridge = type === "vlan" || type === "qinq";
  const showPeers = type === "vxlan" || type === "evpn";
  const showTag = type === "qinq";
  const showEvpn = type === "evpn";

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        {isEdit ? (
          <Button
            aria-label={`${readOnly ? "View" : "Edit"} Zone ${initialData.zone}`}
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
          <Button size="sm">
            <Plus className="h-4 w-4" />
            Create zone
          </Button>
        )}
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {readOnly ? "View zone" : isEdit ? "Edit zone" : "Create SDN zone"}
          </DialogTitle>
        </DialogHeader>
        <fieldset disabled={readOnly} className="min-w-0 space-y-4">
          {/* Zone ID & Type */}
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>Zone ID</Label>
              <Input
                placeholder="myzone"
                value={zone}
                onChange={(e) => {
                  setZone(e.target.value);
                }}
                disabled={isEdit}
              />
            </div>
            <div className="space-y-2">
              <Label>Type</Label>
              <Select value={type} onValueChange={setType} disabled={isEdit}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {ZONE_TYPES.map((t) => (
                    <SelectItem key={t} value={t}>
                      {t}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          {/* Bridge — vlan / qinq */}
          {showBridge && (
            <div className="space-y-2">
              <Label>Bridge</Label>
              <Input
                placeholder="vmbr0"
                value={bridge}
                onChange={(e) => {
                  setBridge(e.target.value);
                }}
              />
            </div>
          )}

          {/* Service VLAN Tag — qinq */}
          {showTag && (
            <div className="space-y-2">
              <Label>Service VLAN tag</Label>
              <Input
                type="number"
                placeholder="100"
                value={tag}
                onChange={(e) => {
                  setTag(e.target.value);
                }}
              />
            </div>
          )}

          {/* Peers — vxlan / evpn */}
          {showPeers && (
            <div className="space-y-2">
              <Label>Peers</Label>
              <Input
                placeholder="10.0.0.1,10.0.0.2"
                value={peers}
                onChange={(e) => {
                  setPeers(e.target.value);
                }}
              />
            </div>
          )}

          {/* EVPN-only fields */}
          {showEvpn && (
            <>
              <div className="grid grid-cols-2 gap-4">
                <div className="space-y-2">
                  <Label>Controller</Label>
                  <Input
                    placeholder="evpnctl"
                    value={controller}
                    onChange={(e) => {
                      setController(e.target.value);
                    }}
                  />
                </div>
                <div className="space-y-2">
                  <Label>VRF VXLAN tag</Label>
                  <Input
                    type="number"
                    placeholder="10000"
                    value={vrfVxlan}
                    onChange={(e) => {
                      setVrfVxlan(e.target.value);
                    }}
                  />
                </div>
              </div>
              <div className="grid grid-cols-2 gap-4">
                <div className="space-y-2">
                  <Label>Exit nodes</Label>
                  <Input
                    placeholder="node1,node2"
                    value={exitnodes}
                    onChange={(e) => {
                      setExitnodes(e.target.value);
                    }}
                  />
                </div>
                <div className="space-y-2">
                  <Label>MAC address</Label>
                  <Input
                    placeholder="auto"
                    value={mac}
                    onChange={(e) => {
                      setMac(e.target.value);
                    }}
                  />
                </div>
              </div>
              <div className="flex items-center gap-6">
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="advertise-subnets"
                    checked={advertiseSubnets}
                    onCheckedChange={(checked) => {
                      setAdvertiseSubnets(checked === true);
                    }}
                  />
                  <Label htmlFor="advertise-subnets" className="cursor-pointer">
                    Advertise subnets
                  </Label>
                </div>
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="disable-arp-nd-suppression"
                    checked={disableArpNdSuppression}
                    onCheckedChange={(checked) => {
                      setDisableArpNdSuppression(checked === true);
                    }}
                  />
                  <Label
                    htmlFor="disable-arp-nd-suppression"
                    className="cursor-pointer"
                  >
                    Disable ARP ND suppression
                  </Label>
                </div>
              </div>
            </>
          )}

          {/* MTU & Nodes — all types */}
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>MTU (optional)</Label>
              <Input
                type="number"
                placeholder="1500"
                value={mtu}
                onChange={(e) => {
                  setMtu(e.target.value);
                }}
              />
            </div>
            <div className="space-y-2">
              <Label>Nodes (optional)</Label>
              <Input
                placeholder="node1,node2"
                value={nodes}
                onChange={(e) => {
                  setNodes(e.target.value);
                }}
              />
            </div>
          </div>

          {/* IPAM & DNS — all types */}
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>IPAM (optional)</Label>
              <Input
                placeholder="pve-ipam"
                value={ipam}
                onChange={(e) => {
                  setIpam(e.target.value);
                }}
              />
            </div>
            <div className="space-y-2">
              <Label>DNS (optional)</Label>
              <Input
                placeholder="powerdns"
                value={dns}
                onChange={(e) => {
                  setDns(e.target.value);
                }}
              />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>Reverse DNS (optional)</Label>
              <Input
                placeholder="168.192.in-addr.arpa"
                value={reversedns}
                onChange={(e) => {
                  setReversedns(e.target.value);
                }}
              />
            </div>
            <div className="space-y-2">
              <Label>DNS zone (optional)</Label>
              <Input
                placeholder="myzone.example.com"
                value={dnszone}
                onChange={(e) => {
                  setDnszone(e.target.value);
                }}
              />
            </div>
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
              disabled={mutation.isPending || !zone || !type}
            >
              {isEdit ? "Save" : "Create"}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
