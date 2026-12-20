/**
 * Loads the Markdown notes body, a lazy chunk, before a test renders notes, so
 * findBy's one second is not spent waiting for it under a loaded full run.
 */
export async function preloadMarkdownNotes(): Promise<void> {
  await import("@/components/MarkdownNotesBody");
}
