import { createContext, use, type ReactNode } from "react";
import { wordRanges } from "@/lib/list-search/word-ranges";

const WordsContext = createContext<readonly string[]>([]);

/** The words the search is looking for, for each Highlight below to mark. */
export function HighlightWords({
  words,
  children,
}: {
  words: readonly string[];
  children: ReactNode;
}) {
  return <WordsContext value={words}>{children}</WordsContext>;
}

/** `text` with the search's words marked in it. */
export function Highlight({ text }: { text: string }) {
  const words = use(WordsContext);
  const ranges = wordRanges(text, words);
  if (ranges.length === 0) return text;
  const parts: ReactNode[] = [];
  let at = 0;
  for (const [start, end] of ranges) {
    if (start > at) parts.push(text.slice(at, start));
    parts.push(
      <mark
        key={start}
        className="rounded-[2px] bg-primary/15 text-inherit dark:bg-primary/25"
      >
        {text.slice(start, end)}
      </mark>,
    );
    at = end;
  }
  if (at < text.length) parts.push(text.slice(at));
  return <>{parts}</>;
}
