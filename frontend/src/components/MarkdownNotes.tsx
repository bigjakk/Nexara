import { lazy, Suspense, useEffect, useId, useState } from "react";
import type { Root } from "hast";
import { useTranslation } from "react-i18next";

import { ErrorBoundary } from "@/components/ErrorBoundary";
import { parseNotesOffThread } from "@/lib/notes-off-thread";
import { cn } from "@/lib/utils";

const Body = lazy(() => import("./MarkdownNotesBody"));

/**
 * The longest note parsed on the page's own thread. The parser is quadratic on
 * crafted input (a 64 KiB note took 38-57 s of the viewer's browser), so a
 * longer one is parsed in a worker, within a budget (notes-off-thread.ts), and
 * shows as plain text until it is done or if it is not.
 */
export const MAX_PARSED_NOTES_CHARS = 8192;

function Plain({ text }: { text: string }) {
  return <span className="whitespace-pre-wrap break-words">{text}</span>;
}

/**
 * Notes shown as Markdown, as Proxmox shows them: links open in a new tab, raw
 * HTML shows as text, and a remote image is a link, not a load. The parser is a
 * lazy chunk: until it arrives, or where it cannot load, the notes show as plain
 * text. Host-agnostic: it takes the text and nothing else.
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
  const idPrefix = `notes-${useId().replace(/[^a-zA-Z0-9]/g, "")}-`;
  if (text.trim() === "") {
    return <p className="text-sm text-muted-foreground">{empty}</p>;
  }
  if (text.length > MAX_PARSED_NOTES_CHARS) {
    return <LongNotes text={text} idPrefix={idPrefix} className={className} />;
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

/**
 * A note past MAX_PARSED_NOTES_CHARS: plain text while a worker formats it,
 * then the formatted note, or plain text with a word on why if the worker took
 * too long, failed, or the browser has none.
 */
function LongNotes({
  text,
  idPrefix,
  className,
}: {
  text: string;
  idPrefix: string;
  className: string | undefined;
}) {
  const { t } = useTranslation("common");
  const [parsed, setParsed] = useState<{
    text: string;
    hast: Root | null;
  } | null>(null);
  useEffect(() => {
    const job = parseNotesOffThread(text, idPrefix);
    let live = true;
    void job.result.then((hast) => {
      if (live) setParsed({ text, hast });
    });
    return () => {
      live = false;
      job.cancel();
    };
  }, [text, idPrefix]);
  // Only the answer for the text on show counts: an edit starts a new parse.
  const answer = parsed?.text === text ? parsed : null;
  if (answer?.hast) {
    const hast = answer.hast;
    return (
      <div className={cn("break-words text-sm", className)}>
        <ErrorBoundary fallback={<Plain text={text} />}>
          <Suspense fallback={<Plain text={text} />}>
            <Body hast={hast} />
          </Suspense>
        </ErrorBoundary>
      </div>
    );
  }
  return (
    <div className={cn("break-words text-sm", className)}>
      {answer !== null && (
        <p className="mb-1 text-xs text-muted-foreground">
          {t("notesEdit.shownPlain")}
        </p>
      )}
      <Plain text={text} />
    </div>
  );
}
