import { lazy, Suspense, useId } from "react";
import { useTranslation } from "react-i18next";

import { ErrorBoundary } from "@/components/ErrorBoundary";
import { cn } from "@/lib/utils";

const Body = lazy(() => import("./MarkdownNotesBody"));

/**
 * The longest note that is parsed. The parser is quadratic on crafted input (a
 * 64 KiB note took 38-57 s of the viewer's browser), and a real note is a few
 * lines, so a longer one shows as plain text and is never parsed.
 */
export const MAX_PARSED_NOTES_CHARS = 8192;

function Plain({ text }: { text: string }) {
  return <span className="whitespace-pre-wrap break-words">{text}</span>;
}

/**
 * Notes shown as Markdown, as Proxmox shows them: links open in a new tab, raw
 * HTML shows as text, and a remote image is a link, not a load. The parser is a
 * lazy chunk: until it arrives, where it cannot load, or past
 * MAX_PARSED_NOTES_CHARS, the notes show as plain text. Host-agnostic: it takes the text and nothing else.
 */
export function MarkdownNotes({
  text,
  empty = "No notes.",
  className,
}: {
  text: string;
  /** Shown for notes that are blank. */
  empty?: string;
  className?: string;
}) {
  const { t } = useTranslation("common");
  const idPrefix = `notes-${useId().replace(/[^a-zA-Z0-9]/g, "")}-`;
  if (text.trim() === "") {
    return <p className="text-sm text-muted-foreground">{empty}</p>;
  }
  if (text.length > MAX_PARSED_NOTES_CHARS) {
    return (
      <div className={cn("break-words text-sm", className)}>
        <p className="mb-1 text-xs text-muted-foreground">
          {t("notesEdit.shownPlain")}
        </p>
        <Plain text={text} />
      </div>
    );
  }
  return (
    <div className={cn("break-words text-sm", className)}>
      <ErrorBoundary fallback={<Plain text={text} />}>
        <Suspense fallback={<Plain text={text} />}>
          <Body text={text} idPrefix={idPrefix} />
        </Suspense>
      </ErrorBoundary>
    </div>
  );
}
