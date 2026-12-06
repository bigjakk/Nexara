import { useState } from "react";
import { Pencil, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useSaveSDNIPMapping } from "../api/network-queries";
import type { SDNIPMapping } from "../types/network";

interface SDNIPMappingDialogProps {
  clusterId: string;
  vnet: string;
  zone: string;
  /** The mapping being edited; without it the dialog adds one. */
  mapping?: SDNIPMapping;
}

const MAC = /^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$/;

/** Proxmox's IpamEdit: an add takes an IP and a MAC; an edit fixes the MAC
 *  and changes the IP, and the VMID that goes with it. */
export function SDNIPMappingDialog({
  clusterId,
  vnet,
  zone,
  mapping,
}: SDNIPMappingDialogProps) {
  const { t } = useTranslation("networks");
  const isEdit = mapping !== undefined;
  const [open, setOpen] = useState(false);
  const [ip, setIp] = useState("");
  const [mac, setMac] = useState("");
  const [vmid, setVmid] = useState("");
  const save = useSaveSDNIPMapping(clusterId);
  const settle = useSaveOutcome(open);
  const errorMessage = save.error instanceof Error ? save.error.message : "";

  const onOpenChange = (next: boolean) => {
    if (next) {
      setIp(mapping?.ip ?? "");
      setMac(mapping?.mac ?? "");
      setVmid(mapping?.vmid !== undefined ? String(mapping.vmid) : "");
      save.reset();
    }
    setOpen(next);
  };

  const vmidBad = vmid !== "" && !(Number(vmid) >= 100);
  const invalid = ip.trim() === "" || !MAC.test(mac) || vmidBad;

  const submit = () => {
    settle(
      save.mutateAsync({
        vnet,
        zone,
        update: isEdit,
        ip: ip.trim(),
        mac,
        ...(isEdit && vmid !== "" ? { vmid: Number(vmid) } : {}),
      }),
      {
        action: t("sdnIpam.saving", { ip: ip.trim() }),
        onSuccess: () => {
          setOpen(false);
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogTrigger asChild>
        {isEdit ? (
          <Button
            aria-label={t("sdnIpam.edit", { mac: mapping.mac ?? mapping.ip })}
            variant="ghost"
            size="icon"
            className="h-8 w-8 text-muted-foreground"
          >
            <Pencil className="h-4 w-4" />
          </Button>
        ) : (
          <Button
            aria-label={t("sdnIpam.addTo", { vnet })}
            variant="ghost"
            size="sm"
          >
            <Plus className="h-4 w-4" />
            {t("sdnIpam.add")}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {isEdit
              ? t("sdnIpam.edit", { mac: mapping.mac ?? mapping.ip })
              : t("sdnIpam.addTo", { vnet })}
          </DialogTitle>
          <DialogDescription>{t("sdnIpam.reserved")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="ipmap-ip">{t("sdnIpam.ipLabel")}</Label>
            <Input
              id="ipmap-ip"
              placeholder="192.0.2.10"
              value={ip}
              onChange={(e) => {
                setIp(e.target.value);
              }}
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="ipmap-mac">{t("sdnIpam.macLabel")}</Label>
            <Input
              id="ipmap-mac"
              placeholder="02:00:00:00:00:01"
              value={mac}
              disabled={isEdit}
              onChange={(e) => {
                setMac(e.target.value.trim());
              }}
            />
            {isEdit && (
              <p className="text-xs text-muted-foreground">
                {t("sdnIpam.macFixed")}
              </p>
            )}
          </div>
          {isEdit && (
            <div className="space-y-2">
              <Label htmlFor="ipmap-vmid">{t("sdnIpam.vmidLabel")}</Label>
              <Input
                id="ipmap-vmid"
                type="number"
                min={100}
                value={vmid}
                onChange={(e) => {
                  setVmid(e.target.value);
                }}
              />
              <p className="text-xs text-muted-foreground">
                {t("sdnIpam.vmidHint")}
              </p>
            </div>
          )}
        </div>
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
            Cancel
          </Button>
          <Button onClick={submit} disabled={save.isPending || invalid}>
            Save
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
