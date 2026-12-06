import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DetailField } from "@/components/DetailField";
import { DefGrid } from "@/components/page/Panel";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { formatBytes } from "@/lib/format";
import { useCephOSDDetails, useCephOSDLVInfo } from "../api/ceph-queries";
import type { CephOSDDevice } from "../types/ceph";

interface OSDDetailsDialogProps {
  clusterId: string;
  osdId: number;
  name: string;
  onClose: () => void;
}

/** Proxmox's OSD details window: General, Network and Devices, with Volume Details. */
export function OSDDetailsDialog({
  clusterId,
  osdId,
  name,
  onClose,
}: OSDDetailsDialogProps) {
  const { t } = useTranslation("ceph");
  const details = useCephOSDDetails(clusterId, osdId);
  const osd = details.data?.osd;
  const yesNo = (v: boolean) => t(v ? "osdDetail.yes" : "osdDetail.no");

  return (
    <Dialog
      open
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("osdDetailsOf", { name })}</DialogTitle>
        </DialogHeader>
        {details.isPending && (
          <p className="text-sm text-muted-foreground">
            {t("osdDetail.loading")}
          </p>
        )}
        {details.isError && (
          <p className="text-sm text-destructive">{details.error.message}</p>
        )}
        {osd !== undefined && details.data !== undefined && (
          <div className="max-h-[70vh] space-y-5 overflow-y-auto">
            <section className="space-y-2">
              <h3 className="text-sm font-semibold">
                {t("osdDetail.general")}
              </h3>
              <DefGrid>
                <DetailField label={t("osdDetail.hostname")}>
                  {osd.hostname}
                </DetailField>
                <DetailField label={t("osdDetail.id")} variant="mono">
                  {String(osd.id)}
                </DetailField>
                <DetailField label={t("osdDetail.memory")} variant="mono">
                  {formatBytes(osd.mem_usage)}
                </DetailField>
                <DetailField label={t("osdDetail.dataPath")} variant="mono">
                  {osd.osd_data}
                </DetailField>
                <DetailField label={t("osdDetail.objectstore")}>
                  {osd.osd_objectstore}
                </DetailField>
                {osd.pid !== undefined && (
                  <DetailField label={t("osdDetail.pid")} variant="mono">
                    {String(osd.pid)}
                  </DetailField>
                )}
                <DetailField label={t("osdDetail.version")} variant="mono">
                  {osd.version}
                </DetailField>
                {osd.encrypted !== undefined && (
                  <DetailField label={t("osdDetail.encrypted")}>
                    {yesNo(osd.encrypted)}
                  </DetailField>
                )}
              </DefGrid>
            </section>
            <section className="space-y-2">
              <h3 className="text-sm font-semibold">
                {t("osdDetail.network")}
              </h3>
              <DefGrid>
                <DetailField label={t("osdDetail.front")} variant="mono">
                  <Addresses value={osd.front_addr} />
                </DetailField>
                <DetailField label={t("osdDetail.back")} variant="mono">
                  <Addresses value={osd.back_addr} />
                </DetailField>
                <DetailField label={t("osdDetail.hbFront")} variant="mono">
                  <Addresses value={osd.hb_front_addr} />
                </DetailField>
                <DetailField label={t("osdDetail.hbBack")} variant="mono">
                  <Addresses value={osd.hb_back_addr} />
                </DetailField>
              </DefGrid>
            </section>
            <section className="space-y-3">
              <h3 className="text-sm font-semibold">
                {t("osdDetail.devices")}
              </h3>
              {details.data.devices.map((device) => (
                <DeviceBlock
                  key={device.device}
                  clusterId={clusterId}
                  osdId={osdId}
                  device={device}
                  yesNo={yesNo}
                />
              ))}
            </section>
          </div>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("osdDetail.close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function DeviceBlock({
  clusterId,
  osdId,
  device,
  yesNo,
}: {
  clusterId: string;
  osdId: number;
  device: CephOSDDevice;
  yesNo: (v: boolean) => string;
}) {
  const { t } = useTranslation("ceph");
  const [show, setShow] = useState(false);
  const lv = useCephOSDLVInfo(clusterId, osdId, device.device, show);

  return (
    <div className="space-y-2 rounded-[8px] border p-3">
      <div className="text-sm font-medium">{device.device}</div>
      <DefGrid>
        <DetailField label={t("osdDetail.devNode")} variant="mono">
          {device.dev_node || "—"}
        </DetailField>
        <DetailField label={t("osdDetail.physical")} variant="mono">
          {device.physical_device || "—"}
        </DetailField>
        <DetailField label={t("osdDetail.size")} variant="mono">
          {formatBytes(device.size)}
        </DetailField>
        <DetailField label={t("osdDetail.discard")}>
          {yesNo(device.support_discard)}
        </DetailField>
        <DetailField label={t("osdDetail.type")}>
          {device.type || "—"}
        </DetailField>
      </DefGrid>
      {!show && (
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            setShow(true);
          }}
        >
          {t("osdDetail.volume")}
        </Button>
      )}
      {show && lv.isPending && (
        <p className="text-sm text-muted-foreground">
          {t("osdDetail.loading")}
        </p>
      )}
      {show && lv.isError && (
        <p className="text-sm text-destructive">{lv.error.message}</p>
      )}
      {lv.data !== undefined && (
        <DefGrid>
          <DetailField label={t("osdDetail.lvName")} variant="mono">
            {lv.data.lv_name}
          </DetailField>
          <DetailField label={t("osdDetail.lvPath")} variant="mono">
            {lv.data.lv_path}
          </DetailField>
          <DetailField label={t("osdDetail.lvSize")} variant="mono">
            {formatBytes(lv.data.lv_size)}
          </DetailField>
          <DetailField label={t("osdDetail.lvUuid")} variant="mono">
            {lv.data.lv_uuid}
          </DetailField>
          <DetailField label={t("osdDetail.vgName")} variant="mono">
            {lv.data.vg_name}
          </DetailField>
          <DetailField label={t("osdDetail.created")}>
            {lv.data.creation_time}
          </DetailField>
        </DefGrid>
      )}
    </div>
  );
}

/** Proxmox's render_ceph_osd_addr: "[v2:ip:port/nonce,v1:...]" as one "v2: ip:port" line each. */
function osdAddressLines(value: string): string[] {
  const inner = value.trim().replace(/^\[(.*)\]$/, "$1");
  const lines: string[] = [];
  for (const part of inner.split(",")) {
    const m = /^(v\d):(.*):(\d*)\/(\d*)$/.exec(part.trim());
    if (m !== null) lines.push(`${m[1] ?? ""}: ${m[2] ?? ""}:${m[3] ?? ""}`);
  }
  return lines.length > 0 ? lines : inner === "" ? [] : [inner];
}

function Addresses({ value }: { value: string }) {
  const lines = osdAddressLines(value);
  if (lines.length === 0) return "—";
  return (
    <>
      {lines.map((line) => (
        <span key={line} className="block">
          {line}
        </span>
      ))}
    </>
  );
}
