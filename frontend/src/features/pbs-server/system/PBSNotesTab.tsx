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
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSNodeNotes, useUpdatePBSNodeOptions } from "./api/system-queries";

/** Nexara's limit on the notes; PBS sets none, and the PVE datacenter's notes allow the same. */
const NOTES_MAX = 65536;

/**
 * The server's notes, node.cfg's description, as PBS's Notes tab shows them.
 * Edit reads them again and sends the text with that read's save token, so a
 * change made in PBS meanwhile is refused (409) rather than overwritten.
 */
export function PBSNotesTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-system");
  const query = usePBSNodeNotes(pbsId);
  const update = useUpdatePBSNodeOptions(pbsId);
  const [opened, setOpened] = useState<{ text: string; token: string } | null>(
    null,
  );
  const [opening, setOpening] = useState(false);
  const [readError, setReadError] = useState<string | null>(null);

  const edit = () => {
    setOpening(true);
    setReadError(null);
    void query.refetch().then(
      (result) => {
        setOpening(false);
        if (result.isError || result.data === undefined) {
          setReadError(
            t("notes.readFailed", { message: describeError(result.error) }),
          );
          return;
        }
        setOpened({
          text: result.data.description,
          token: result.data.save_token,
        });
      },
      () => {
        setOpening(false);
      },
    );
  };

  if (query.data === undefined && isPBSRefusal(query.error)) {
    return <PBSPrivilegeNotice error={query.error} />;
  }

  return (
    <Panel
      title={t("notes.title")}
      actions={
        query.data !== undefined ? (
          <Button variant="outline" size="sm" onClick={edit} disabled={opening}>
            <Pencil className="mr-2 h-4 w-4" />
            {t("notes.edit")}
          </Button>
        ) : undefined
      }
    >
      {query.data !== undefined ? (
        <MarkdownNotes text={query.data.description} empty={t("notes.empty")} />
      ) : (
        <QueryStateNotice
          query={query}
          subject={t("notes.subject")}
          empty={null}
        />
      )}
      {readError !== null && (
        <p role="alert" className="mt-2 text-sm text-destructive">
          {readError}
        </p>
      )}
      {opened !== null && (
        <NotesEditDialog
          title={t("notes.dialogTitle")}
          initial={opened.text}
          maxLength={NOTES_MAX}
          help={t("notes.help")}
          action={t("notes.saving")}
          onSave={(text) =>
            update
              .mutateAsync({ description: text, save_token: opened.token })
              .catch((e: unknown) => {
                if (e instanceof ApiClientError && e.status === 409) {
                  throw new Error(t("notes.changed"));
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
