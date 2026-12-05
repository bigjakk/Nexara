/**
 * A transaction's terminal log, in Proxmox's styled form: bold, dim and the
 * basic foreground colours as SGR escapes, each one setting the complete style
 * (proxmox-widget-toolkit node/APTUtils.js renderTermLog).
 */
const STYLES: Record<string, TermStyle> = {
  "1": "bold",
  "2": "dim",
  "31": "red",
  "32": "green",
  "33": "yellow",
  "34": "blue",
  "35": "magenta",
  "36": "cyan",
};

export type TermStyle =
  "bold" | "dim" | "red" | "green" | "yellow" | "blue" | "magenta" | "cyan";

export interface TermSegment {
  text: string;
  /** The styles in force; empty for plain text. */
  styles: TermStyle[];
}

/**
 * The output as text with the styles in force over each part. A code that is
 * not one of the eight is dropped, and the text is never read as markup:
 * the caller puts it in as text.
 */
export function renderTermLog(output: string): TermSegment[] {
  const segments: TermSegment[] = [];
  let styles: TermStyle[] = [];
  // Splitting on a capture group puts each escape's parameters at an odd index.
  // eslint-disable-next-line no-control-regex
  for (const [i, part] of output.split(/\u001b\[([0-9;]*)m/).entries()) {
    if (i % 2 === 1) {
      styles = part
        .split(";")
        .map((param) => STYLES[param])
        .filter((s): s is TermStyle => s !== undefined);
    } else if (part !== "") {
      segments.push({ text: part, styles });
    }
  }
  return segments;
}
