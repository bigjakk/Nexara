import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Pencil } from "lucide-react";
import { MarkdownNotes } from "@/components/MarkdownNotes";
import { Button } from "@/components/ui/button";
import { useDatastoreConfig } from "../api/pbs-datastore-queries";
import { DatastoreOptionDialog } from "./DatastoreOptionDialogs";

/**
 * The datastore's comment as PBS's Summary shows it (Notes.js): rendered as
 * Markdown, with a pencil for a role that may change the datastore. Shown when
 * there is a comment or the role can write one.
 */
export function DatastoreComment({
  pbsId,
  store,
  canManage,
}: {
  pbsId: string;
  store: string;
  canManage: boolean;
}) {
  const { t } = useTranslation("backup");
  const { data: config } = useDatastoreConfig(pbsId, store);
  const [editing, setEditing] = useState(false);
  // Nothing until the configuration is read: the Configuration card shows the
  // loading and could-not-read states, and an empty "None" would be a guess.
  if (config === undefined) return null;
  const comment = config.comment ?? "";
  if (comment === "" && !canManage) return null;
  return (
    <div className="border-t px-[18px] pb-3 pt-4">
      <div className="flex items-center pb-2">
        <h3 className="text-[13.5px] font-semibold">
          {t("datastoreComment.title")}
        </h3>
        {canManage && (
          <Button
            aria-label={t("datastoreComment.edit")}
            variant="ghost"
            size="icon"
            className="ml-1 h-6 w-6 text-muted-foreground"
            onClick={() => {
              setEditing(true);
            }}
          >
            <Pencil className="h-3.5 w-3.5" />
          </Button>
        )}
      </div>
      <MarkdownNotes text={comment} empty={t("datastoreComment.none")} />
      {editing && (
        <DatastoreOptionDialog
          pbsId={pbsId}
          store={store}
          editor="comment"
          onClose={() => {
            setEditing(false);
          }}
        />
      )}
    </div>
  );
}
