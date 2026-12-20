import type { Root } from "hast";

import { notesToHast } from "./markdown-notes";

/** A note to format, and the heading id prefix of the page that shows it. */
export interface NotesJob {
  text: string;
  idPrefix: string;
}

/** What the worker says: that it has loaded, then the note's tree. */
export type NotesReply = { kind: "ready" } | { kind: "tree"; tree: Root };

// The project's lib is DOM only: this is the slice of a worker's scope it uses.
const scope = self as unknown as {
  onmessage: ((e: MessageEvent<NotesJob>) => void) | null;
  postMessage: (reply: NotesReply) => void;
};

scope.onmessage = (e) => {
  scope.postMessage({
    kind: "tree",
    tree: notesToHast(e.data.text, e.data.idPrefix),
  });
};
scope.postMessage({ kind: "ready" });
