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
import {
  useCreateSDNVNet,
  useUpdateSDNVNet,
  useSDNZones,
} from "../api/network-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { sdnUpdateBody } from "../lib/sdn-edit";
import type {
  SDNVNet,
  CreateSDNVNetRequest,
  UpdateSDNVNetRequest,
} from "../types/network";
import { useTranslation } from "react-i18next";

interface CreateSDNVNetDialogProps {
  clusterId: string;
  initialData?: SDNVNet;
  /** With initialData: show the VNet without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
}

export function CreateSDNVNetDialog({
  clusterId,
  initialData,
  readOnly = false,
}: CreateSDNVNetDialogProps) {
  const { t } = useTranslation("networks");
  const isEdit = initialData !== undefined;
  const [open, setOpen] = useState(false);
  const [vnet, setVnet] = useState("");
  const [zone, setZone] = useState("");
  const [tag, setTag] = useState("");
  const [alias, setAlias] = useState("");
  const [vlanaware, setVlanaware] = useState(false);
  const [isolate, setIsolate] = useState(false);

  const { data: zones } = useSDNZones(clusterId);
  const create = useCreateSDNVNet(clusterId);
  const settle = useSaveOutcome(open);
  const update = useUpdateSDNVNet(clusterId);
  const { data: cluster } = useCluster(open ? clusterId : "");
  const pveVersion = cluster?.pve_version ?? "";
  const mutation = isEdit ? update : create;
  const errorMessage =
    mutation.error instanceof Error ? mutation.error.message : "";

  useEffect(() => {
    if (open && initialData) {
      setVnet(initialData.vnet);
      setZone(initialData.zone);
      setTag(initialData.tag ? String(initialData.tag) : "");
      setAlias(initialData.alias ?? "");
      setVlanaware(initialData.vlanaware === 1);
      setIsolate(initialData.isolate === 1);
    }
    if (open && !initialData) {
      setVnet("");
      setZone("");
      setTag("");
      setAlias("");
      setVlanaware(false);
      setIsolate(false);
    }
  }, [open, initialData]);

  const handleSubmit = () => {
    if (!vnet || !zone) return;
    const params: CreateSDNVNetRequest = { vnet, zone };
    if (tag) params.tag = Number(tag);
    if (alias) params.alias = alias;
    if (vlanaware) params.vlanaware = 1;
    if (isolate) params.isolate = 1;

    if (isEdit) {
      // A flag unticked goes in delete, but only one that was set: before
      // pve-network 0.9.9 there is no isolate-ports option, and naming it fails.
      const updateParams = sdnUpdateBody<UpdateSDNVNetRequest>(
        {
          zone: initialData.zone,
          tag: initialData.tag,
          alias: initialData.alias,
          vlanaware: initialData.vlanaware,
          isolate: initialData.isolate,
        },
        {
          zone,
          tag: Number(tag),
          alias,
          vlanaware: vlanaware ? 1 : 0,
          isolate: isolate ? 1 : 0,
        },
        { isolate: "isolate-ports" },
        pveVersion,
      );
      settle(
        update.mutateAsync({ vnet: initialData.vnet, params: updateParams }),
        {
          action: t("sdnVNetActions.saving", { vnet: initialData.vnet }),
          onSuccess: () => {
            setOpen(false);
          },
          onError: () => undefined, // shown below from the mutation's state
        },
      );
    } else {
      settle(create.mutateAsync(params), {
        action: t("sdnVNetActions.creating", { vnet }),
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
            aria-label={`${readOnly ? "View" : "Edit"} VNet ${initialData.vnet}`}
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
            Create VNet
          </Button>
        )}
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {readOnly ? "View VNet" : isEdit ? "Edit VNet" : "Create SDN VNet"}
          </DialogTitle>
        </DialogHeader>
        <fieldset disabled={readOnly} className="min-w-0 space-y-4">
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>VNet ID</Label>
              <Input
                placeholder="myvnet"
                value={vnet}
                onChange={(e) => {
                  setVnet(e.target.value);
                }}
                disabled={isEdit}
              />
            </div>
            <div className="space-y-2">
              <Label>Zone</Label>
              <Select value={zone} onValueChange={setZone} disabled={readOnly}>
                <SelectTrigger>
                  <SelectValue placeholder="Select zone" />
                </SelectTrigger>
                <SelectContent>
                  {zones?.map((z) => (
                    <SelectItem key={z.zone} value={z.zone}>
                      {z.zone} ({z.type})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>VLAN tag (optional)</Label>
              <Input
                type="number"
                placeholder="100"
                value={tag}
                onChange={(e) => {
                  setTag(e.target.value);
                }}
              />
            </div>
            <div className="space-y-2">
              <Label>Alias (optional)</Label>
              <Input
                placeholder="My VNet"
                value={alias}
                onChange={(e) => {
                  setAlias(e.target.value);
                }}
              />
            </div>
          </div>
          <div className="flex items-center gap-2">
            <Checkbox
              id="vlanaware"
              checked={vlanaware}
              onCheckedChange={(checked) => {
                setVlanaware(checked === true);
              }}
            />
            <Label htmlFor="vlanaware">VLAN aware</Label>
          </div>
          <div className="flex items-center gap-2">
            <Checkbox
              id="isolate"
              checked={isolate}
              onCheckedChange={(checked) => {
                setIsolate(checked === true);
              }}
            />
            <Label htmlFor="isolate">Isolate ports</Label>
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
              disabled={mutation.isPending || !vnet || !zone}
            >
              {isEdit ? "Save" : "Create"}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
