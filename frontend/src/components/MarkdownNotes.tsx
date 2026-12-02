import { lazy, Suspense, useId } from "react";

import { ErrorBoundary } from "@/components/ErrorBoundary";
import { cn } from "@/lib/utils";

const Body = lazy(() => import("./MarkdownNotesBody"));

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
