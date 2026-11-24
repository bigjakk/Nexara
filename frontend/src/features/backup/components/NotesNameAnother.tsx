import { useTranslation } from "react-i18next";
import { notesNameAnother } from "../lib/archive-hints";

/**
 * An archive whose notes give another name than the guest's: perhaps an
 * earlier holder of the VMID. Said as what the notes say; the hover says why
 * it may matter.
 */
export function NotesNameAnother({
  notes,
  guestName,
  notGuests,
}: {
  notes: string;
  guestName: string | null | undefined;
  /** Names that are not a guest's, such as the cluster's and its nodes'. */
  notGuests?: readonly (string | null | undefined)[] | undefined;
}) {
  const { t } = useTranslation("backup");
  const named = notesNameAnother(notes, guestName, notGuests);
  if (named === null || !guestName) return null;
  return (
    <div
      className="mt-0.5 text-[11.5px] text-amber-700 dark:text-amber-400"
      title={t("pveNotesNameAnotherHint")}
    >
      {t("pveNotesNameAnother", { name: named, guest: guestName })}
    </div>
  );
}
