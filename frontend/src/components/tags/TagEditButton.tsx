import { useId, useState } from "react";
import { Pencil } from "lucide-react";
import { useTranslation } from "react-i18next";
import { TagInput } from "@/components/tags/TagInput";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  useContainerConfig,
  useSetResourceConfig,
  useVMConfig,
} from "@/features/vms/api/vm-queries";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { splitTags } from "@/lib/tags";

/**
 * The pencil on a guest's tags, as Proxmox's header editor (qemu/Config.js).
 * It reads the config again and saves with that read's digest, so a change made
 * in Proxmox meanwhile is refused (409) rather than overwritten. Emptied tags
 * are deleted from the config, as Proxmox's editor sends them.
 */
export function TagEditButton({
  clusterId,
  vmId,
  kind,
  name,
}: {
  clusterId: string;
  vmId: string;
  kind: "vm" | "ct";
  name: string;
}) {
  const { t } = useTranslation("vms");
  // One read per kind: the other gets an empty id and stays disabled.
  const vmConfig = useVMConfig(clusterId, kind === "vm" ? vmId : "");
  const ctConfig = useContainerConfig(clusterId, kind === "ct" ? vmId : "");
  const query = kind === "vm" ? vmConfig : ctConfig;
  const [opened, setOpened] = useState<{
    tags: string;
    digest: string | null;
  } | null>(null);
  const [opening, setOpening] = useState(false);
  const [readError, setReadError] = useState("");

  const open = () => {
    setOpening(true);
    setReadError("");
    void query.refetch().then(
      (result) => {
        setOpening(false);
        if (result.isError || result.data === undefined) {
          setReadError(describeError(result.error));
          return;
        }
        const tags = result.data["tags"];
        const digest = result.data["digest"];
        setOpened({
          tags: typeof tags === "string" ? tags : "",
          digest: typeof digest === "string" ? digest : null,
        });
      },
      () => {
        setOpening(false);
      },
    );
  };

  return (
    <>
      <Button
        variant="ghost"
        size="sm"
        className="h-6 w-6 p-0 text-muted-foreground"
        title={t("tagInput.edit")}
        aria-label={t("tagInput.edit")}
        onClick={open}
        disabled={opening}
      >
        <Pencil className="h-3 w-3" />
      </Button>
      {readError !== "" && (
        <span role="alert" className="text-xs text-destructive">
          {readError}
        </span>
      )}
      {opened !== null && (
        <TagEditDialog
          clusterId={clusterId}
          vmId={vmId}
          kind={kind}
          name={name}
          initial={opened.tags}
          digest={opened.digest}
          onClose={() => {
            setOpened(null);
          }}
        />
      )}
    </>
  );
}

function TagEditDialog({
  clusterId,
  vmId,
  kind,
  name,
  initial,
  digest,
  onClose,
}: {
  clusterId: string;
  vmId: string;
  kind: "vm" | "ct";
  name: string;
  initial: string;
  digest: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("vms");
  const { t: tc } = useTranslation("common");
  const setConfig = useSetResourceConfig(true);
  const settle = useSaveOutcome();
  const [tags, setTags] = useState(initial);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const fieldId = useId();

  const save = () => {
    if (pending) return;
    // Nothing changed: no write, and so no audit row.
    if (splitTags(tags).join(";") === splitTags(initial).join(";")) {
      onClose();
      return;
    }
    setPending(true);
    setError("");
    const emptied = splitTags(tags).length === 0;
    settle(
      setConfig
        .mutateAsync({
          clusterId,
          resourceId: vmId,
          kind,
          fields: {
            ...(emptied ? { delete: "tags" } : { tags }),
            ...(digest !== null ? { digest } : {}),
          },
        })
        .catch((e: unknown) => {
          if (e instanceof ApiClientError && e.status === 409) {
            throw new Error(t("tagInput.changed"));
          }
          throw e;
        }),
      {
        action: t("tagInput.saving", { name }),
        onSuccess: onClose,
        onError: (e) => {
          setPending(false);
          setError(describeError(e) || t("tagInput.saveFailed"));
        },
      },
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(isOpen) => {
        if (!isOpen && !pending) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("tagInput.title", { name })}</DialogTitle>
        </DialogHeader>
        <TagInput
          id={fieldId}
          value={tags}
          original={initial}
          onChange={setTags}
          clusterId={clusterId}
          disabled={pending}
        />
        {error !== "" && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={pending}>
            {tc("cancel")}
          </Button>
          <Button onClick={save} disabled={pending}>
            {pending ? tc("saving") : tc("save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
