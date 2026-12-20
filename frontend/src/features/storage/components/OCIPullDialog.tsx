import { useState, useEffect } from "react";
import { Container } from "lucide-react";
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
import { TaskProgressBanner } from "@/features/vms/components/TaskProgressBanner";
import { useOCITags, usePullOCIImage } from "../api/storage-queries";
import { splitOCIReference } from "../lib/oci-reference";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { Trans, useTranslation } from "react-i18next";

interface OCIPullDialogProps {
  clusterId: string;
  storageId: string;
  /**
   * With `open` the dialog is controlled and draws no trigger of its own: the
   * caller opens it, from a menu item.
   */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}

// Pragmatic client-side validator matching the backend regex. Catches obvious
// garbage; Proxmox itself enforces the strict Docker reference grammar.
const REFERENCE_PATTERN = /^[A-Za-z0-9._\-/:@]+$/;
const FILENAME_PATTERN = /^[A-Za-z0-9._-]+$/;

export function OCIPullDialog({
  clusterId,
  storageId,
  open: openProp,
  onOpenChange,
}: OCIPullDialogProps) {
  const { t } = useTranslation("storage");
  const [internalOpen, setInternalOpen] = useState(false);
  const controlled = openProp !== undefined;
  const open = controlled ? openProp : internalOpen;
  const setOpen = (v: boolean) => {
    if (!controlled) setInternalOpen(v);
    onOpenChange?.(v);
  };
  const [reference, setReference] = useState("");
  const [tag, setTag] = useState("");
  const [tags, setTags] = useState<string[]>([]);
  const [filename, setFilename] = useState("");
  const [taskUpid, setTaskUpid] = useState<string | null>(null);
  const [failedUpid, setFailedUpid] = useState<string | null>(null);
  const pullMutation = usePullOCIImage();
  const tagsMutation = useOCITags();
  const settle = useSaveOutcome(open);
  const queryClient = useQueryClient();

  const repoTrimmed = reference.trim();
  const tagTrimmed = tag.trim();
  const referenceTrimmed = tagTrimmed
    ? `${repoTrimmed}:${tagTrimmed}`
    : repoTrimmed;
  const canQueryTags = splitOCIReference(repoTrimmed)?.tag === "";
  const filenameTrimmed = filename.trim();
  const referencePatternOk =
    referenceTrimmed.length > 0 &&
    referenceTrimmed.length <= 512 &&
    REFERENCE_PATTERN.test(referenceTrimmed);
  // Proxmox's oci-registry-pull takes `reference:tag` only: a tag is required.
  const referenceValid = referencePatternOk && tagTrimmed.length > 0;
  const filenameValid =
    filenameTrimmed.length === 0 ||
    (filenameTrimmed.length <= 64 && FILENAME_PATTERN.test(filenameTrimmed));

  // A typed `repo:tag` moves its tag to the Tag box, but never mid-typing: only
  // when the field is left (a paste included).
  function moveTagOut(text: string): boolean {
    const split = splitOCIReference(text.trim());
    if (!split?.tag) return false;
    setReference(split.repo);
    setTag(split.tag);
    setTags([]);
    return true;
  }

  function handleSubmit() {
    if (!referenceValid || !filenameValid) return;
    setTaskUpid(null);
    setFailedUpid(null);
    settle(
      pullMutation.mutateAsync({
        clusterId,
        storageId,
        data: {
          reference: referenceTrimmed,
          ...(filenameTrimmed && { file_name: filenameTrimmed }),
        },
      }),
      {
        action: t("ociPullDialogActions.pullingReferenceTrimmed", {
          referenceTrimmed,
        }),
        onSuccess: (data) => {
          if (data.upid) {
            setTaskUpid(data.upid);
          }
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  }

  function handleReset() {
    setReference("");
    setTag("");
    setTags([]);
    tagsMutation.reset();
    setFilename("");
    setTaskUpid(null);
    setFailedUpid(null);
    pullMutation.reset();
  }

  useEffect(() => {
    if (!open) {
      handleReset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const isBusy = pullMutation.isPending || taskUpid !== null;

  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (!v && isBusy) return;
        setOpen(v);
      }}
    >
      {!controlled && (
        <DialogTrigger asChild>
          <Button size="sm" variant="outline">
            <Container className="mr-2 h-4 w-4" />
            {t("ociPullDialog.pullOciImage")}
          </Button>
        </DialogTrigger>
      )}
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("ociPullDialog.pullFromAnOciRegistry")}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4">
          <div className="rounded-md bg-amber-500/10 p-3 text-[12.5px]">
            <p className="font-medium text-amber-700 dark:text-amber-400">
              {t("ociPullDialog.techPreviewProxmoxVe91")}
            </p>
            <p className="mt-1 text-muted-foreground">
              <Trans
                t={t}
                i18nKey="ociPullDialog.theNodeMustHaveSkopeo"
                components={{ code: <code className="font-mono" /> }}
              />
            </p>
          </div>

          <div className="space-y-2">
            <Label htmlFor="oci-reference">
              {t("ociPullDialog.imageReference")}
            </Label>
            <Input
              id="oci-reference"
              placeholder="docker.io/library/nginx:latest"
              value={reference}
              onChange={(e) => {
                setReference(e.target.value);
                setTags([]);
              }}
              onBlur={(e) => {
                moveTagOut(e.target.value);
              }}
              disabled={isBusy}
              autoComplete="off"
              spellCheck={false}
            />
            <p className="text-xs text-muted-foreground">
              <Trans
                t={t}
                i18nKey="ociPullDialog.fullDockerStyleReferenceRegistry"
                components={{ code: <code /> }}
              />
            </p>
            <div className="flex items-end gap-2">
              <div className="flex-1 space-y-1">
                <Label htmlFor="oci-tag">{t("ociPullDialog.tag")}</Label>
                <Input
                  id="oci-tag"
                  list="oci-tag-options"
                  placeholder="latest"
                  value={tag}
                  onChange={(e) => {
                    setTag(e.target.value);
                  }}
                  disabled={isBusy}
                  autoComplete="off"
                  spellCheck={false}
                />
                <datalist id="oci-tag-options">
                  {tags.map((name) => (
                    <option key={name} value={name} />
                  ))}
                </datalist>
              </div>
              <Button
                type="button"
                variant="outline"
                disabled={!canQueryTags || isBusy || tagsMutation.isPending}
                onClick={() => {
                  tagsMutation.mutate(
                    { clusterId, storageId, reference: repoTrimmed },
                    {
                      onSuccess: (names) => {
                        setTags(names);
                        setTag("");
                      },
                    },
                  );
                }}
              >
                {tagsMutation.isPending
                  ? t("ociPullDialog.querying")
                  : t("ociPullDialog.queryTags")}
              </Button>
            </div>
            {tagsMutation.isError && (
              <p className="text-xs text-destructive">
                {tagsMutation.error instanceof Error
                  ? tagsMutation.error.message
                  : t("ociPullDialog.couldNotListTheTags")}
              </p>
            )}
            {reference !== "" && !referencePatternOk && (
              <p className="text-xs text-destructive">
                <Trans
                  t={t}
                  i18nKey="ociPullDialog.referenceMustBe1512"
                  components={{ code: <code /> }}
                />
              </p>
            )}
          </div>

          <div className="space-y-2">
            <Label htmlFor="oci-filename">
              <Trans
                t={t}
                i18nKey="ociPullDialog.filenameOptional"
                components={{
                  muted: <span className="text-muted-foreground" />,
                }}
              />
            </Label>
            <Input
              id="oci-filename"
              placeholder={t("ociPullDialog.autoGeneratedFromReference")}
              value={filename}
              onChange={(e) => {
                setFilename(e.target.value);
              }}
              disabled={isBusy}
              autoComplete="off"
              spellCheck={false}
            />
            <p className="text-xs text-muted-foreground">
              <Trans
                t={t}
                i18nKey="ociPullDialog.serverAppendsTarLeaveBlank"
                components={{ code: <code /> }}
              />
            </p>
            {filename !== "" && !filenameValid && (
              <p className="text-xs text-destructive">
                <Trans
                  t={t}
                  i18nKey="ociPullDialog.upTo64CharsOnly"
                  components={{ code: <code /> }}
                />
              </p>
            )}
          </div>

          {(taskUpid ?? failedUpid) && (
            <TaskProgressBanner
              clusterId={clusterId}
              upid={taskUpid ?? failedUpid}
              description={t("ociPullDialog.pullReference", {
                referenceTrimmed,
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
              disabled={!referenceValid || !filenameValid || isBusy}
              className="w-full"
            >
              {pullMutation.isPending
                ? t("ociPullDialog.dispatching")
                : t("ociPullDialog.pullImage")}
            </Button>
          )}

          {pullMutation.isError && (
            <p className="text-sm text-destructive">
              {pullMutation.error instanceof Error
                ? pullMutation.error.message
                : t("ociPullDialog.pullFailed")}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
