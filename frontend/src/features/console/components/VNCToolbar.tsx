import { Fragment, useCallback, useState } from "react";
import { createPortal } from "react-dom";
import {
  Maximize2,
  Minimize2,
  Power,
  Info,
  ChevronDown,
  Disc,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import type RFB from "@novnc/novnc";
import { cn } from "@/lib/utils";
import type { ConsoleTab } from "../types/console";
import { useConsoleSession } from "@/stores/console-store";
import { useVM, useVMAction, useVMConfig } from "@/features/vms/api/vm-queries";
import { useStopOverrule } from "@/features/vms/lib/useStopOverrule";
import { CheckField } from "@/components/page/Field";
import {
  actionVerb,
  lifecycleActions,
  useGuestActionAllowed,
} from "@/features/vms/lib/vm-action-defs";
import type { VMAction, VMActionOptions } from "@/features/vms/types/vm";
import { useTaskLogStore } from "@/stores/task-log-store";
import {
  isCloudInitVolume,
  parseDriveMedia,
} from "@/features/vms/lib/vm-config-parsers";
import { useMountISO } from "../api/console-queries";
import { ISOPickerDialog } from "./ISOPickerDialog";
import { ConsoleInputControls } from "./ConsoleInputControls";
import { guestState } from "@/lib/guest-state";
import { useTranslation } from "react-i18next";

interface VNCToolbarProps {
  rfb: RFB | null;
  tab: ConsoleTab;
  /**
   * The floating window's maximize/restore. A console in a browser tab of its
   * own has no window to size; its page offers fullscreen instead.
   */
  windowControls?: boolean;
  /**
   * Where the controls go when the console's page has a toolbar of its own:
   * they join it, so the display has one bar above it and not two. Null until
   * that toolbar has mounted. Omitted, the controls are a bar of their own.
   */
  slot?: HTMLElement | null | undefined;
}

/** A quiet control: an icon, and its word where the bar has the room. */
const TOOL =
  "h-7 shrink-0 gap-1.5 px-2 text-[12.5px] font-normal text-muted-foreground hover:text-foreground";

export function VNCToolbar({
  rfb,
  tab,
  windowControls = true,
  slot,
}: VNCToolbarProps) {
  const { t } = useTranslation("console");
  const windowMode = useConsoleSession((s) => s.windowMode);
  const setWindowMode = useConsoleSession((s) => s.setWindowMode);
  const isMaximized = windowMode === "maximized";
  const [confirmAction, setConfirmAction] = useState<{
    action: VMAction;
    label: string;
  } | null>(null);
  const [infoOpen, setInfoOpen] = useState(false);
  const [isoPickerOpen, setIsoPickerOpen] = useState(false);

  const hasResource = tab.resourceId !== undefined && tab.kind !== undefined;
  const vmKind = tab.kind ?? "vm";

  const { data: vmData } = useVM(tab.clusterID, tab.resourceId ?? "", vmKind);
  // A halted VM's QEMU state, as the guest page's actions read it.
  const vmStatus = vmData ? guestState(vmData.status, vmData.run_state) : "";

  const isVM = tab.kind === "vm" || tab.type === "vm_vnc";
  const { data: vmConfig } = useVMConfig(
    tab.clusterID,
    isVM ? (tab.resourceId ?? "") : "",
  );
  // The VM's CD/DVD drives, sorted by key. The cloud-init drive is also
  // media=cdrom but is not one to mount on or eject.
  const cdDrives = (() => {
    if (!vmConfig) return [];
    const drives: { key: string; iso: string | null }[] = [];
    for (const key of Object.keys(vmConfig).sort()) {
      const val = vmConfig[key];
      if (typeof val !== "string" || !/^(ide|sata|scsi)\d+$/.test(key)) {
        continue;
      }
      const media = parseDriveMedia(val);
      if (!media.cdrom || isCloudInitVolume(media.file)) continue;
      drives.push({
        key,
        iso: media.file === "none" || media.file === "" ? null : media.file,
      });
    }
    return drives;
  })();
  const manyDrives = cdDrives.length > 1;
  // Which drive the picker mounts on: named only when there are several.
  const [pickerDevice, setPickerDevice] = useState<string | undefined>();
  const currentISO = manyDrives
    ? (cdDrives.find((d) => d.key === pickerDevice)?.iso ?? null)
    : (cdDrives[0]?.iso ?? null);
  const mountISO = useMountISO();

  const actionMutation = useVMAction();
  const setPanelOpen = useTaskLogStore((s) => s.setPanelOpen);
  const setFocusedTask = useTaskLogStore((s) => s.setFocusedTask);

  const allowed = useGuestActionAllowed();
  const overrule = useStopOverrule(
    tab.clusterID,
    tab.resourceId ?? "",
    vmKind,
    confirmAction?.action === "stop",
  );
  const visibleActions = hasResource
    ? lifecycleActions.filter(
        (a) => a.showWhen(vmStatus, vmKind) && allowed(a.action, vmKind),
      )
    : [];

  function executeAction(
    action: VMAction,
    label: string,
    options?: VMActionOptions,
  ) {
    if (!tab.resourceId || !tab.kind) return;
    const vmName = tab.label.split(": ")[1] ?? "";
    const description = `${label} ${vmName}`.trim();
    actionMutation.mutate(
      {
        clusterId: tab.clusterID,
        resourceId: tab.resourceId,
        kind: tab.kind,
        action,
        options,
      },
      {
        onSuccess: (data) => {
          setFocusedTask({
            clusterId: tab.clusterID,
            upid: data.upid,
            description,
          });
          setPanelOpen(true);
        },
      },
    );
    setConfirmAction(null);
  }

  function handlePowerAction(
    action: VMAction,
    label: string,
    needsConfirm: boolean,
  ) {
    if (needsConfirm) {
      setConfirmAction({ action, label });
    } else {
      executeAction(action, label);
    }
  }

  const handleToggleMaximize = useCallback(() => {
    setWindowMode(isMaximized ? "floating" : "maximized");
  }, [isMaximized, setWindowMode]);

  // The words beside the icons show once the bar they sit in is wide enough:
  // sooner in a bar of their own than in one shared with the console's name.
  const word = slot === undefined ? "hidden @2xl:inline" : "hidden @5xl:inline";

  const controls = (
    <>
      {/* Power controls */}
      {hasResource && visibleActions.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size="sm"
              aria-label={t("vncToolbar.power")}
              title={t("vncToolbar.power")}
              className={TOOL}
            >
              <Power className="h-3.5 w-3.5" />
              <span className={word}>{t("vncToolbar.power")}</span>
              <ChevronDown className="h-3 w-3 opacity-60" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            {visibleActions.map((config) => (
              <DropdownMenuItem
                key={config.action}
                onClick={() => {
                  handlePowerAction(
                    config.action,
                    actionVerb(config),
                    config.needsConfirm,
                  );
                }}
              >
                <span className="mr-2">{config.icon}</span>
                {config.label}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}

      {/* Media (ISO mount/eject) — VM only, and execute:vm */}
      {isVM && tab.resourceId && allowed("media", "vm") && (
        <>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                variant="ghost"
                size="sm"
                aria-label={t("vncToolbar.media")}
                title={t("vncToolbar.media")}
                className={TOOL}
              >
                <Disc className="h-3.5 w-3.5" />
                <span className={word}>{t("vncToolbar.media")}</span>
                <ChevronDown className="h-3 w-3 opacity-60" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start">
              {(manyDrives ? cdDrives : [undefined]).map((drive) => (
                <DropdownMenuItem
                  key={drive?.key ?? "mount"}
                  onClick={() => {
                    setPickerDevice(drive?.key);
                    setIsoPickerOpen(true);
                  }}
                >
                  {drive
                    ? t("vncToolbar.mountISOOn", { device: drive.key })
                    : t("vncToolbar.mountISO")}
                </DropdownMenuItem>
              ))}
              {cdDrives
                .filter((d) => d.iso !== null)
                .map((drive) => (
                  <Fragment key={drive.key}>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      onClick={() => {
                        if (tab.resourceId) {
                          mountISO.mutate({
                            clusterId: tab.clusterID,
                            vmId: tab.resourceId,
                            volid: "none",
                            device: manyDrives ? drive.key : undefined,
                          });
                        }
                      }}
                    >
                      {manyDrives
                        ? t("vncToolbar.ejectCDROMOn", { device: drive.key })
                        : t("vncToolbar.ejectCDROM")}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      disabled
                      className="text-xs text-muted-foreground"
                    >
                      {t("vncToolbar.currentCurrentISO", {
                        currentISO: drive.iso,
                      })}
                    </DropdownMenuItem>
                  </Fragment>
                ))}
            </DropdownMenuContent>
          </DropdownMenu>

          <ISOPickerDialog
            open={isoPickerOpen}
            onOpenChange={setIsoPickerOpen}
            clusterId={tab.clusterID}
            node={tab.node}
            vmResourceId={tab.resourceId}
            currentISO={currentISO}
            device={pickerDevice}
          />
        </>
      )}

      <ConsoleInputControls
        rfb={rfb}
        name={tab.label}
        className={TOOL}
        wordClassName={word}
      />

      {/* Connection info */}
      <Button
        variant="ghost"
        size="sm"
        aria-label={t("vncToolbar.connectionInfo")}
        title={t("vncToolbar.connectionInfo")}
        className={TOOL}
        onClick={() => {
          setInfoOpen(true);
        }}
      >
        <Info className="h-3.5 w-3.5" />
        <span className={word}>{t("vncToolbar.info")}</span>
      </Button>

      {/* Maximize / Restore (console window, not browser) */}
      {windowControls && (
        <Button
          variant="ghost"
          size="sm"
          onClick={handleToggleMaximize}
          title={
            isMaximized ? t("vncToolbar.restore") : t("vncToolbar.maximize")
          }
          className={cn(TOOL, "ml-auto")}
        >
          {isMaximized ? (
            <Minimize2 className="h-3.5 w-3.5" />
          ) : (
            <Maximize2 className="h-3.5 w-3.5" />
          )}
        </Button>
      )}
    </>
  );

  const dialogs = (
    <>
      {/* Confirm dangerous action dialog */}
      <Dialog
        open={confirmAction !== null}
        onOpenChange={(open) => {
          if (!open) setConfirmAction(null);
        }}
      >
        <DialogContent className="max-w-xs">
          <DialogHeader>
            <DialogTitle>
              {t("vncToolbar.confirmLabel", { label: confirmAction?.label })}
            </DialogTitle>
          </DialogHeader>
          <p className="text-sm text-muted-foreground">
            {lifecycleActions.find((a) => a.action === confirmAction?.action)
              ?.consequence ??
              (vmKind === "ct"
                ? t("vncToolbar.confirmActionContainer", {
                    label: confirmAction?.label.toLowerCase(),
                  })
                : t("vncToolbar.confirmActionVm", {
                    label: confirmAction?.label.toLowerCase(),
                  }))}
          </p>
          {confirmAction?.action === "stop" && overrule.shown && (
            <CheckField {...overrule.field} />
          )}
          <div className="flex justify-end gap-2 pt-2">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setConfirmAction(null);
              }}
            >
              {t("vncToolbar.cancel")}
            </Button>
            <Button
              variant="destructive"
              size="sm"
              onClick={() => {
                if (!confirmAction) return;
                executeAction(
                  confirmAction.action,
                  confirmAction.label,
                  confirmAction.action === "stop"
                    ? overrule.options
                    : undefined,
                );
              }}
            >
              {confirmAction?.label}
            </Button>
          </div>
        </DialogContent>
      </Dialog>

      {/* Connection info dialog */}
      <Dialog open={infoOpen} onOpenChange={setInfoOpen}>
        <DialogContent className="max-w-xs">
          <DialogHeader>
            <DialogTitle>{t("vncToolbar.connectionInfo2")}</DialogTitle>
          </DialogHeader>
          <div className="space-y-1.5 text-sm">
            <div className="flex justify-between">
              <span className="text-muted-foreground">
                {t("vncToolbar.node")}
              </span>
              <span className="font-medium">{tab.node}</span>
            </div>
            {tab.vmid !== undefined && (
              <div className="flex justify-between">
                <span className="text-muted-foreground">
                  {t("vncToolbar.vmid")}
                </span>
                <span className="font-medium">{String(tab.vmid)}</span>
              </div>
            )}
            <div className="flex justify-between">
              <span className="text-muted-foreground">
                {t("vncToolbar.type")}
              </span>
              <span className="font-medium">{tab.type}</span>
            </div>
            <div className="flex justify-between">
              <span className="text-muted-foreground">
                {t("vncToolbar.status")}
              </span>
              <span className="font-medium capitalize">{tab.status}</span>
            </div>
            {vmData && (
              <div className="flex justify-between">
                <span className="text-muted-foreground">
                  {t("vncToolbar.vmStatus")}
                </span>
                <span className="font-medium capitalize">{vmData.status}</span>
              </div>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </>
  );

  // Joined to the page's toolbar. The dialogs stay here: they portal
  // themselves, and are not the toolbar's to lay out.
  if (slot !== undefined) {
    return (
      <>
        {slot !== null && createPortal(controls, slot)}
        {dialogs}
      </>
    );
  }
  return (
    <div className="@container border-b bg-card">
      <div className="flex items-center gap-0.5 overflow-x-auto px-2 py-1">
        {controls}
      </div>
      {dialogs}
    </div>
  );
}
