import { useEffect, useState } from "react";
import { Download } from "lucide-react";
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
import { Checkbox } from "@/components/ui/checkbox";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { TaskProgressBanner } from "@/features/vms/components/TaskProgressBanner";
import { deriveFilenameFromURL } from "@/lib/derive-filename";
import { formatBytes } from "@/lib/format";
import { useQueryURLMetadata } from "@/features/vms/api/import-queries";
import {
  CHECKSUM_ALGORITHMS,
  type ChecksumAlgorithm,
  useDownloadURL,
} from "../api/storage-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { Trans, useTranslation } from "react-i18next";

interface URLDownloadDialogProps {
  clusterId: string;
  storageId: string;
  supportedContent: string;
  /** The storage row's node, which Query URL asks and the download runs on. */
  nodeName: string;
}

type Decompression = "" | "gz" | "lzo" | "zst" | "bz2";

type ContentType = "iso" | "vztmpl" | "import";

export function URLDownloadDialog({
  clusterId,
  storageId,
  supportedContent,
  nodeName,
}: URLDownloadDialogProps) {
  const { t } = useTranslation("storage");
  const supportsIso = supportedContent.includes("iso");
  const supportsVztmpl = supportedContent.includes("vztmpl");
  const supportsImport = supportedContent.includes("import");

  const initialContent: ContentType = supportsIso
    ? "iso"
    : supportsVztmpl
      ? "vztmpl"
      : "import";

  const [open, setOpen] = useState(false);
  const [content, setContent] = useState<ContentType>(initialContent);
  const [url, setUrl] = useState("");
  const [filename, setFilename] = useState("");
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [checksum, setChecksum] = useState("");
  const [checksumAlgorithm, setChecksumAlgorithm] =
    useState<ChecksumAlgorithm>("sha256");
  const [decompression, setDecompression] = useState<Decompression>("");
  const [verifyCerts, setVerifyCerts] = useState(true);
  // What Query URL found, and for which URL and certificate setting: Query is
  // offered again once either changes, as in Proxmox's dialog.
  const [meta, setMeta] = useState<{
    size: string | null;
    mimetype: string | null;
  } | null>(null);
  const [queriedFor, setQueriedFor] = useState<string | null>(null);
  const queryMutation = useQueryURLMetadata();
  const [taskUpid, setTaskUpid] = useState<string | null>(null);
  const [failedUpid, setFailedUpid] = useState<string | null>(null);
  const downloadMutation = useDownloadURL();
  const settle = useSaveOutcome(open);
  const queryClient = useQueryClient();

  const urlTrimmed = url.trim();
  const filenameTrimmed = filename.trim();
  const urlValid =
    urlTrimmed.length > 0 &&
    urlTrimmed.length <= 2048 &&
    /^https?:\/\//i.test(urlTrimmed);
  const filenameValid =
    filenameTrimmed.length > 0 &&
    filenameTrimmed.length <= 255 &&
    !filenameTrimmed.includes("/") &&
    !filenameTrimmed.includes("\\") &&
    !filenameTrimmed.includes("..");

  const queryKey = `${urlTrimmed}\n${String(verifyCerts)}`;

  // Proxmox's Query URL (window/DownloadUrlToStorage.js): the file name, size
  // and MIME type the node finds; an ISO's compression suffix becomes its
  // decompression.
  function handleQuery() {
    if (!urlValid || !nodeName) return;
    setMeta(null);
    queryMutation.mutate(
      {
        clusterId,
        node: nodeName,
        url: urlTrimmed,
        verifyCertificates: verifyCerts,
      },
      {
        onSuccess: (data) => {
          setQueriedFor(queryKey);
          let name = data.filename ?? "";
          let compression: Decompression = "";
          const suffix = /^(.+)\.(gz|lzo|zst|bz2)$/i.exec(name);
          if (content === "iso" && suffix?.[1] && suffix[2]) {
            name = suffix[1];
            compression = suffix[2].toLowerCase() as Decompression;
          }
          if (name) setFilename(name);
          setDecompression(compression);
          setMeta({
            size: data.size ? formatBytes(data.size) : null,
            mimetype: data.mimetype ?? null,
          });
        },
      },
    );
  }

  function handleUrlBlur() {
    if (!filename && urlValid) {
      const derived = deriveFilenameFromURL(urlTrimmed);
      if (derived) setFilename(derived);
    }
  }

  function handleSubmit() {
    if (!urlValid || !filenameValid) return;
    setTaskUpid(null);
    setFailedUpid(null);
    settle(
      downloadMutation.mutateAsync({
        clusterId,
        storageId,
        data: {
          url: urlTrimmed,
          content,
          filename: filenameTrimmed,
          ...(checksum.trim() && {
            checksum: checksum.trim(),
            checksum_algorithm: checksumAlgorithm,
          }),
          // Proxmox decompresses an ISO only (Status.pm download_url).
          ...(content === "iso" &&
            decompression && { decompression_algorithm: decompression }),
          ...(!verifyCerts && { verify_certificates: false }),
        },
      }),
      {
        action: t("urlDownloadDialogActions.downloadingFilenameTrimmed", {
          filenameTrimmed,
        }),
        onSuccess: (data) => {
          if (data.upid) setTaskUpid(data.upid);
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  function handleReset() {
    setUrl("");
    setFilename("");
    setChecksum("");
    setChecksumAlgorithm("sha256");
    setDecompression("");
    setVerifyCerts(true);
    setMeta(null);
    setQueriedFor(null);
    queryMutation.reset();
    setShowAdvanced(false);
    setTaskUpid(null);
    setFailedUpid(null);
    setContent(initialContent);
    downloadMutation.reset();
  }

  useEffect(() => {
    if (!open) handleReset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  if (!supportsIso && !supportsVztmpl && !supportsImport) return null;

  const isBusy = downloadMutation.isPending || taskUpid !== null;

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (!v && isBusy) return;
        setOpen(v);
      }}
    >
      <DialogTrigger asChild>
        <Button size="sm" variant="outline" className="gap-1.5">
          <Download className="h-4 w-4" />
          {t("urlDownloadDialog.downloadFromUrl")}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("urlDownloadDialog.downloadFromUrl")}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-2">
            <Label>{t("urlDownloadDialog.contentType")}</Label>
            <div>
              <Segmented<ContentType>
                aria-label={t("urlDownloadDialog.contentType")}
                size="md"
                value={content}
                onValueChange={setContent}
                options={[
                  ...(supportsIso
                    ? [
                        {
                          value: "iso" as const,
                          label: t("urlDownloadDialog.isoImage"),
                          disabled: isBusy,
                        },
                      ]
                    : []),
                  ...(supportsVztmpl
                    ? [
                        {
                          value: "vztmpl" as const,
                          label: t("urlDownloadDialog.ctTemplate"),
                          disabled: isBusy,
                        },
                      ]
                    : []),
                  ...(supportsImport
                    ? [
                        {
                          value: "import" as const,
                          label: t("urlDownloadDialog.import"),
                          disabled: isBusy,
                        },
                      ]
                    : []),
                ]}
              />
            </div>
          </div>

          <div className="space-y-2">
            <Label htmlFor="url-input">{t("urlDownloadDialog.url")}</Label>
            <div className="flex gap-2">
              <Input
                id="url-input"
                placeholder="https://example.com/file.iso"
                value={url}
                onChange={(e) => {
                  setUrl(e.target.value);
                  setMeta(null);
                }}
                onBlur={handleUrlBlur}
                disabled={isBusy}
                autoComplete="off"
                spellCheck={false}
              />
              <Button
                type="button"
                variant="outline"
                onClick={handleQuery}
                disabled={
                  !urlValid ||
                  !nodeName ||
                  isBusy ||
                  queryMutation.isPending ||
                  queriedFor === queryKey
                }
              >
                {t("urlDownloadDialog.queryUrl")}
              </Button>
            </div>
            {url !== "" && !urlValid && (
              <p className="text-xs text-destructive">
                {t("urlDownloadDialog.mustBeAnHttpS")}
              </p>
            )}
          </div>

          <div className="space-y-2">
            <Label htmlFor="url-filename">
              {t("urlDownloadDialog.filename")}
            </Label>
            <Input
              id="url-filename"
              placeholder="file.iso"
              value={filename}
              onChange={(e) => {
                setFilename(e.target.value);
              }}
              disabled={isBusy}
              autoComplete="off"
              spellCheck={false}
            />
            {filename !== "" && !filenameValid && (
              <p className="text-xs text-destructive">
                <Trans
                  t={t}
                  i18nKey="urlDownloadDialog.filenameMustBe255"
                  components={{ code: <code /> }}
                />
              </p>
            )}
            {meta && (
              <p className="text-xs text-muted-foreground">
                {t("urlDownloadDialog.fileSizeMetaSize", {
                  size: meta.size ?? t("urlDownloadDialog.unknown"),
                  mimetype: meta.mimetype ?? t("urlDownloadDialog.unknown"),
                })}
              </p>
            )}
          </div>

          <button
            type="button"
            onClick={() => {
              setShowAdvanced((v) => !v);
            }}
            className="text-xs text-muted-foreground hover:text-foreground"
            disabled={isBusy}
          >
            {showAdvanced
              ? t("urlDownloadDialog.hideAdvancedOptions")
              : t("urlDownloadDialog.showAdvancedOptions")}
          </button>

          {showAdvanced && (
            <div className="space-y-3 border-t pt-4">
              <div className="grid grid-cols-3 gap-2">
                <div className="col-span-2 space-y-1">
                  <Label htmlFor="checksum">
                    {t("urlDownloadDialog.checksum")}
                  </Label>
                  <Input
                    id="checksum"
                    placeholder={t("urlDownloadDialog.hexEncodedDigest")}
                    value={checksum}
                    onChange={(e) => {
                      setChecksum(e.target.value);
                    }}
                    disabled={isBusy}
                    autoComplete="off"
                    spellCheck={false}
                  />
                </div>
                <div className="space-y-1">
                  <Label>{t("urlDownloadDialog.algorithm")}</Label>
                  <Select
                    value={checksumAlgorithm}
                    onValueChange={(v) => {
                      setChecksumAlgorithm(v as typeof checksumAlgorithm);
                    }}
                    disabled={isBusy}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {CHECKSUM_ALGORITHMS.map((a) => (
                        <SelectItem key={a.value} value={a.value}>
                          {a.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
              {content === "iso" && (
                <div className="space-y-1">
                  <Label htmlFor="url-decompression">
                    {t("urlDownloadDialog.decompression")}
                  </Label>
                  <Select
                    value={decompression || "none"}
                    onValueChange={(v) => {
                      setDecompression(
                        v === "none" ? "" : (v as Decompression),
                      );
                    }}
                    disabled={isBusy}
                  >
                    <SelectTrigger id="url-decompression">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="none">
                        {t("urlDownloadDialog.none")}
                      </SelectItem>
                      <SelectItem value="gz">gzip</SelectItem>
                      <SelectItem value="zst">zstd</SelectItem>
                      <SelectItem value="bz2">bzip2</SelectItem>
                      <SelectItem value="lzo">lzo</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              )}
              <div className="flex items-center gap-2">
                <Checkbox
                  id="verify-certs"
                  checked={verifyCerts}
                  onCheckedChange={(v) => {
                    setVerifyCerts(v === true);
                    setMeta(null);
                  }}
                  disabled={isBusy}
                />
                <Label htmlFor="verify-certs" className="text-sm font-normal">
                  {t("urlDownloadDialog.verifyTlsCertificates")}
                </Label>
              </div>
            </div>
          )}

          {(taskUpid ?? failedUpid) && (
            <TaskProgressBanner
              clusterId={clusterId}
              upid={taskUpid ?? failedUpid}
              description={t("urlDownloadDialog.downloadFilename", {
                filenameTrimmed,
              })}
              onComplete={(success) => {
                void queryClient.invalidateQueries({
                  queryKey: [
                    "clusters",
                    clusterId,
                    "storage",
                    storageId,
                    "content",
                  ],
                });
                setTaskUpid(null);
                // A failed task keeps its banner, which gives Proxmox's
                // reason, and the form is free to try again.
                if (!success) {
                  setFailedUpid((failed) => taskUpid ?? failed);
                  return;
                }
                setOpen(false);
              }}
            />
          )}

          {!taskUpid && (
            <Button
              onClick={handleSubmit}
              disabled={!urlValid || !filenameValid || isBusy}
              className="w-full"
            >
              {downloadMutation.isPending
                ? t("urlDownloadDialog.dispatching")
                : t("urlDownloadDialog.download")}
            </Button>
          )}

          {downloadMutation.isError && (
            <p className="text-sm text-destructive">
              {downloadMutation.error instanceof Error
                ? downloadMutation.error.message
                : t("urlDownloadDialog.downloadFailed")}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
