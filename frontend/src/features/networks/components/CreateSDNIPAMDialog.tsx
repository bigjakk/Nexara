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
import { Eye, Plus, Pencil } from "lucide-react";
import { useCreateSDNIPAM, useUpdateSDNIPAM } from "../api/network-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { FINGERPRINT, sdnOffers, sdnUpdateBody } from "../lib/sdn-edit";
import { PVE_FEATURES } from "@/lib/pve-version";
import { FingerprintField } from "./SDNNodePicker";
import type {
  SDNIPAM,
  CreateSDNIPAMRequest,
  UpdateSDNIPAMRequest,
} from "../types/network";
import { useTranslation } from "react-i18next";

interface CreateSDNIPAMDialogProps {
  clusterId: string;
  initialData?: SDNIPAM;
  /** With initialData: show the IPAM without letting it change, for a role
   *  without manage:network. */
  readOnly?: boolean;
}

const IPAM_TYPES = ["pve", "netbox", "phpipam"] as const;

export function CreateSDNIPAMDialog({
  clusterId,
  initialData,
  readOnly = false,
}: CreateSDNIPAMDialogProps) {
  const { t } = useTranslation("networks");
  const isEdit = initialData !== undefined;
  const [open, setOpen] = useState(false);
  const [ipam, setIpam] = useState("");
  const [type, setType] = useState<string>("pve");
  const [url, setUrl] = useState("");
  const [token, setToken] = useState("");
  const [section, setSection] = useState("");
  const [fingerprint, setFingerprint] = useState("");

  const create = useCreateSDNIPAM(clusterId);
  const settle = useSaveOutcome(open);
  const update = useUpdateSDNIPAM(clusterId);
  const { data: cluster } = useCluster(open ? clusterId : "");
  const pveVersion = cluster?.pve_version ?? "";
  const mutation = isEdit ? update : create;
  const errorMessage =
    mutation.error instanceof Error ? mutation.error.message : "";

  useEffect(() => {
    if (open && initialData) {
      setIpam(initialData.ipam);
      setType(initialData.type);
      setUrl(initialData.url ?? "");
      setToken(initialData.token ?? "");
      setSection(
        initialData.section !== undefined ? String(initialData.section) : "",
      );
      setFingerprint(initialData.fingerprint ?? "");
    }
    if (open && !initialData) {
      setIpam("");
      setType("pve");
      setUrl("");
      setToken("");
      setSection("");
      setFingerprint("");
    }
  }, [open, initialData]);

  // Only phpIPAM takes a section (Ipams/PhpIpamPlugin.pm); NetBox refuses one.
  const showSection = type === "phpipam";
  const offersFingerprint = sdnOffers(
    pveVersion,
    PVE_FEATURES.SDN_FINGERPRINT,
    Boolean(initialData?.fingerprint),
  );
  const fingerprintBad = fingerprint !== "" && !FINGERPRINT.test(fingerprint);

  const handleSubmit = () => {
    if (!ipam || !type) return;
    const params: CreateSDNIPAMRequest = { ipam, type };
    if (url) params.url = url;
    if (token) params.token = token;
    if (section && showSection) params.section = Number(section);
    if (fingerprint && offersFingerprint) params.fingerprint = fingerprint;

    if (isEdit) {
      const updateParams = sdnUpdateBody<UpdateSDNIPAMRequest>(
        {
          url: initialData.url,
          token: initialData.token,
          ...(showSection ? { section: initialData.section } : {}),
          ...(offersFingerprint
            ? { fingerprint: initialData.fingerprint }
            : {}),
        },
        {
          url,
          token,
          ...(showSection ? { section: Number(section) } : {}),
          ...(offersFingerprint ? { fingerprint } : {}),
        },
        {},
        pveVersion,
      );
      settle(
        update.mutateAsync({ ipam: initialData.ipam, params: updateParams }),
        {
          action: t("sdnIPAMActions.saving", { ipam: initialData.ipam }),
          onSuccess: () => {
            setOpen(false);
          },
          onError: () => undefined, // shown below from the mutation's state
        },
      );
    } else {
      settle(create.mutateAsync(params), {
        action: t("sdnIPAMActions.creating", { ipam }),
        onSuccess: () => {
          setOpen(false);
        },
        onError: () => undefined, // shown below from the mutation's state
      });
    }
  };

  const showExternalFields = type !== "pve";

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        {isEdit ? (
          <Button
            aria-label={`${readOnly ? "View" : "Edit"} IPAM ${initialData.ipam}`}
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
            Create IPAM
          </Button>
        )}
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {readOnly ? "View IPAM" : isEdit ? "Edit IPAM" : "Create SDN IPAM"}
          </DialogTitle>
        </DialogHeader>
        <fieldset disabled={readOnly} className="min-w-0 space-y-4">
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label>IPAM ID</Label>
              <Input
                placeholder="myipam"
                value={ipam}
                onChange={(e) => {
                  setIpam(e.target.value);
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
                  {IPAM_TYPES.map((t) => (
                    <SelectItem key={t} value={t}>
                      {t}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          {showExternalFields && (
            <>
              <div className="space-y-2">
                <Label>URL</Label>
                <Input
                  placeholder="https://ipam.example.com/api"
                  value={url}
                  onChange={(e) => {
                    setUrl(e.target.value);
                  }}
                />
              </div>
              <div className="grid grid-cols-2 gap-4">
                <div className="space-y-2">
                  <Label>Token</Label>
                  <Input
                    type="password"
                    placeholder="API token"
                    value={token}
                    onChange={(e) => {
                      setToken(e.target.value);
                    }}
                  />
                </div>
                {showSection && (
                  <div className="space-y-2">
                    <Label htmlFor="ipam-section">
                      {t("sdnPluginDialog.section")}
                    </Label>
                    <Input
                      id="ipam-section"
                      type="number"
                      placeholder="1"
                      value={section}
                      onChange={(e) => {
                        setSection(e.target.value);
                      }}
                    />
                  </div>
                )}
              </div>
              {offersFingerprint && (
                <FingerprintField
                  id="ipam-fingerprint"
                  value={fingerprint}
                  bad={fingerprintBad}
                  onChange={setFingerprint}
                />
              )}
            </>
          )}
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
              disabled={mutation.isPending || !ipam || !type || fingerprintBad}
            >
              {isEdit ? "Save" : "Create"}
            </Button>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
