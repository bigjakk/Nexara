import { useState } from "react";
import { Pencil } from "lucide-react";
import { useTranslation } from "react-i18next";

import { MarkdownNotes } from "@/components/MarkdownNotes";
import { NotesEditDialog } from "@/components/NotesEditDialog";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Button } from "@/components/ui/button";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  useContainerConfig,
  useSetResourceConfig,
  useVMConfig,
} from "../api/vm-queries";
import type { ResourceKind } from "../types/vm";

/** Proxmox's limit on a guest's `description`. */
const GUEST_NOTES_MAX = 8192;

/**
 * A guest's notes, the `description` of its config, as Proxmox's Summary shows
 * them. Edit reads the config again and sends the text with that read's digest,
 * so a change made in Proxmox meanwhile is refused (409) rather than overwritten.
 */
export function GuestNotesPanel({
  clusterId,
  vmId,
  name,
  kind,
  canEdit,
}: {
  clusterId: string;
  vmId: string;
  name: string;
  kind: ResourceKind;
  canEdit: boolean;
}) {
  const { t } = useTranslation("vms");
  // One read per kind: the other gets an empty id and stays disabled.
  const vmConfig = useVMConfig(clusterId, kind === "vm" ? vmId : "");
  const ctConfig = useContainerConfig(clusterId, kind === "ct" ? vmId : "");
  const query = kind === "vm" ? vmConfig : ctConfig;
  const setConfig = useSetResourceConfig(true);
  const [opened, setOpened] = useState<{
    text: string;
    digest: string | null;
  } | null>(null);
  const [opening, setOpening] = useState(false);
  const [readError, setReadError] = useState<string | null>(null);

  const description =
    typeof query.data?.["description"] === "string"
      ? query.data["description"]
      : "";

  const edit = () => {
    setOpening(true);
    setReadError(null);
    void query.refetch().then(
      (result) => {
        setOpening(false);
        if (result.isError || result.data === undefined) {
          // The cached notes keep the read's notice from showing, so say it here.
          setReadError(
            t("guestNotes.readFailed", {
              message: describeError(result.error),
            }),
          );
          return;
        }
        const text = result.data["description"];
        const digest = result.data["digest"];
        setOpened({
          text: typeof text === "string" ? text : "",
          digest: typeof digest === "string" ? digest : null,
        });
      },
      () => {
        setOpening(false);
      },
    );
  };

  return (
    <Panel
      title={t("guestNotes.title")}
      actions={
        canEdit && query.data !== undefined ? (
          <Button variant="outline" size="sm" onClick={edit} disabled={opening}>
            <Pencil className="mr-2 h-4 w-4" />
            {t("guestNotes.edit")}
          </Button>
        ) : undefined
      }
    >
      {query.data === undefined ? (
        <QueryStateNotice
          query={query}
          subject={t("guestNotes.subject")}
          empty={null}
        />
      ) : (
        <MarkdownNotes text={description} empty={t("guestNotes.empty")} />
      )}
      {readError !== null && (
        <p role="alert" className="mt-2 text-sm text-destructive">
          {readError}
        </p>
      )}
      {opened !== null && (
        <NotesEditDialog
          title={t("guestNotes.dialogTitle", { name })}
          initial={opened.text}
          maxLength={GUEST_NOTES_MAX}
          help={t("guestNotes.help")}
          action={t("guestNotes.saving", { name })}
          onSave={(text) =>
            setConfig
              .mutateAsync({
                clusterId,
                resourceId: vmId,
                kind,
                fields: {
                  description: text,
                  ...(opened.digest !== null ? { digest: opened.digest } : {}),
                },
              })
              .catch((e: unknown) => {
                if (e instanceof ApiClientError && e.status === 409) {
                  throw new Error(t("guestNotes.changed"));
                }
                throw e;
              })
          }
          onClose={() => {
            setOpened(null);
          }}
        />
      )}
    </Panel>
  );
}
