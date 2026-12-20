import { useState, useRef, useCallback } from "react";
import { Upload } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { UsageBar } from "@/components/UsageBar";
import { formatBytes } from "@/lib/format";
import { TaskProgressBanner } from "@/features/vms/components/TaskProgressBanner";
import {
  CHECKSUM_ALGORITHMS,
  type ChecksumAlgorithm,
  useUploadFile,
} from "../api/storage-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useTranslation } from "react-i18next";

interface UploadDialogProps {
  clusterId: string;
  storageId: string;
  supportedContent: string;
}

type ContentType = "iso" | "vztmpl";

export function UploadDialog({
  clusterId,
  storageId,
  supportedContent,
}: UploadDialogProps) {
  const { t } = useTranslation("storage");
  const [open, setOpen] = useState(false);
  const [contentType, setContentType] = useState<ContentType>("iso");
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  // Proxmox's Hash algorithm and Checksum: None sends neither.
  const [checksumAlgorithm, setChecksumAlgorithm] = useState<
    ChecksumAlgorithm | ""
  >("");
  const [checksum, setChecksum] = useState("");
  const [progress, setProgress] = useState<number | null>(null);
  const [taskUpid, setTaskUpid] = useState<string | null>(null);
  const [failedUpid, setFailedUpid] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const uploadMutation = useUploadFile();
  // The dialog shows a failure itself (the hook opts out of the app's toast),
  // and one that lands after it has gone is toasted instead.
  const settle = useSaveOutcome(open);
  const queryClient = useQueryClient();

  const supportsIso = supportedContent.includes("iso");
  const supportsVztmpl = supportedContent.includes("vztmpl");

  const onProgress = useCallback((percent: number) => {
    setProgress(percent);
  }, []);

  if (!supportsIso && !supportsVztmpl) return null;

  function handleUpload() {
    if (!selectedFile) return;
    setProgress(0);
    setTaskUpid(null);
    setFailedUpid(null);
    settle(
      uploadMutation.mutateAsync({
        clusterId,
        storageId,
        content: contentType,
        file: selectedFile,
        checksumAlgorithm: checksumAlgorithm || undefined,
        checksum: checksum.trim() || undefined,
        onProgress,
      }),
      {
        action: t("uploadDialogActions.uploadingName", {
          name: selectedFile.name,
        }),
        onSuccess: (data) => {
          setProgress(null);
          if (data.upid) {
            setTaskUpid(data.upid);
          }
        },
        onError: () => {
          setProgress(null);
        },
      },
    );
  }

  function handleTaskComplete(success: boolean) {
    void queryClient.invalidateQueries({
      queryKey: ["clusters", clusterId, "storage", storageId, "content"],
    });
    setTaskUpid(null);
    // A failed task keeps its banner, which gives Proxmox's reason, and the
    // file stays chosen to try again.
    if (!success) {
      setFailedUpid((failed) => taskUpid ?? failed);
      return;
    }
    setOpen(false);
    setSelectedFile(null);
    setChecksumAlgorithm("");
    setChecksum("");
    if (fileInputRef.current) fileInputRef.current.value = "";
  }

  function handleReset() {
    setProgress(null);
    setTaskUpid(null);
    setFailedUpid(null);
    setSelectedFile(null);
    setChecksumAlgorithm("");
    setChecksum("");
    uploadMutation.reset();
    if (fileInputRef.current) fileInputRef.current.value = "";
  }

  const isBusy = uploadMutation.isPending || taskUpid !== null;
  const checksumMissing = checksumAlgorithm !== "" && checksum.trim() === "";

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (!v && isBusy) return; // prevent closing during upload/copy
        setOpen(v);
        if (!v) {
          handleReset();
        }
      }}
    >
      <DialogTrigger asChild>
        <Button size="sm" className="gap-1.5">
          <Upload className="h-4 w-4" />
          {t("uploadDialog.upload")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("uploadDialog.uploadToStorage")}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-2">
            <Label>{t("uploadDialog.contentType")}</Label>
            <div>
              <Segmented<ContentType>
                aria-label={t("uploadDialog.contentType")}
                size="md"
                value={contentType}
                onValueChange={setContentType}
                options={[
                  ...(supportsIso
                    ? [
                        {
                          value: "iso" as const,
                          label: t("uploadDialog.isoImage"),
                          disabled: isBusy,
                        },
                      ]
                    : []),
                  ...(supportsVztmpl
                    ? [
                        {
                          value: "vztmpl" as const,
                          label: t("uploadDialog.ctTemplate"),
                          disabled: isBusy,
                        },
                      ]
                    : []),
                ]}
              />
            </div>
          </div>
          <div className="space-y-2">
            <Label htmlFor="upload-file">{t("uploadDialog.file")}</Label>
            <Input
              id="upload-file"
              ref={fileInputRef}
              type="file"
              accept={
                contentType === "iso"
                  ? ".iso,.img"
                  : ".tar,.tar.gz,.tar.xz,.tar.zst,.tar.bz2"
              }
              onChange={(e) => {
                setSelectedFile(e.target.files?.[0] ?? null);
              }}
              disabled={isBusy}
            />
          </div>
          {selectedFile && !isBusy && (
            <p className="text-xs text-muted-foreground">
              {selectedFile.name} ({formatBytes(selectedFile.size)})
            </p>
          )}
          <div className="grid grid-cols-3 gap-2">
            <div className="space-y-1">
              <Label htmlFor="upload-checksum-algorithm">
                {t("uploadDialog.hashAlgorithm")}
              </Label>
              <Select
                value={checksumAlgorithm || "none"}
                onValueChange={(v) => {
                  setChecksumAlgorithm(
                    v === "none" ? "" : (v as ChecksumAlgorithm),
                  );
                  if (v === "none") setChecksum("");
                }}
                disabled={isBusy}
              >
                <SelectTrigger id="upload-checksum-algorithm">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t("uploadDialog.none")}</SelectItem>
                  {CHECKSUM_ALGORITHMS.map((a) => (
                    <SelectItem key={a.value} value={a.value}>
                      {a.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="col-span-2 space-y-1">
              <Label htmlFor="upload-checksum">
                {t("uploadDialog.checksum")}
              </Label>
              <Input
                id="upload-checksum"
                placeholder={t("uploadDialog.noneLower")}
                value={checksum}
                onChange={(e) => {
                  setChecksum(e.target.value);
                }}
                disabled={isBusy || checksumAlgorithm === ""}
                autoComplete="off"
                spellCheck={false}
              />
            </div>
          </div>

          {/* Upload progress (browser → Nexara → Proxmox) */}
          {progress !== null && (
            <div className="space-y-1.5">
              <div className="flex justify-between text-[12.5px] tabular-nums text-muted-foreground">
                <span>{t("uploadDialog.uploadingToProxmox")}</span>
                <span>{String(progress)}%</span>
              </div>
              <UsageBar percent={progress} progress />
            </div>
          )}

          {/* Proxmox task progress (file import/copy on the node) */}
          {(taskUpid ?? failedUpid) && (
            <TaskProgressBanner
              clusterId={clusterId}
              upid={taskUpid ?? failedUpid}
              description={t("uploadDialog.uploadName", {
                name: selectedFile?.name ?? t("uploadDialog.fileLower"),
              })}
              onComplete={handleTaskComplete}
            />
          )}

          {!taskUpid && (
            <Button
              onClick={handleUpload}
              disabled={!selectedFile || isBusy || checksumMissing}
              className="w-full"
            >
              {uploadMutation.isPending
                ? t("uploadDialog.uploading")
                : t("uploadDialog.upload")}
            </Button>
          )}
          {uploadMutation.isError && (
            <p className="text-sm text-destructive">
              {uploadMutation.error instanceof Error
                ? uploadMutation.error.message
                : t("uploadDialog.uploadFailed")}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
