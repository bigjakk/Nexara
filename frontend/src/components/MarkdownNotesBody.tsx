import { useMemo } from "react";
import type { ReactNode } from "react";
import type { Root } from "hast";
import { toJsxRuntime } from "hast-util-to-jsx-runtime";
import type { Components } from "hast-util-to-jsx-runtime";
import { Fragment, jsx, jsxs } from "react/jsx-runtime";

import { notesToHast } from "@/lib/markdown-notes";

type Props<T extends keyof React.JSX.IntrinsicElements> =
  React.JSX.IntrinsicElements[T];

// Notes sit in small panels: headings are only a little larger than the text.
const heading =
  (Tag: "h3" | "h4" | "h5") =>
  ({ children, id }: Props<"h1">) => (
    <Tag id={id} className="mt-3 mb-1 font-semibold first:mt-0">
      {children}
    </Tag>
  );

const COMPONENTS: Partial<Components> = {
  h1: heading("h3"),
  h2: heading("h3"),
  h3: heading("h4"),
  h4: heading("h5"),
  h5: heading("h5"),
  h6: heading("h5"),
  p: ({ children }: Props<"p">) => (
    <p className="my-2 first:mt-0">{children}</p>
  ),
  a: ({ children, href, target, rel }: Props<"a">) => (
    <a
      href={href}
      target={target}
      rel={rel}
      className="text-primary underline underline-offset-2"
    >
      {children}
    </a>
  ),
  ul: ({ children, className }: Props<"ul">) => (
    <ul
      className={`my-2 space-y-0.5 pl-5 ${
        className?.includes("contains-task-list") === true
          ? "list-none pl-0"
          : "list-disc"
      }`}
    >
      {children}
    </ul>
  ),
  ol: ({ children, start }: Props<"ol">) => (
    <ol start={start} className="my-2 list-decimal space-y-0.5 pl-5">
      {children}
    </ol>
  ),
  blockquote: ({ children }: Props<"blockquote">) => (
    <blockquote className="my-2 border-l-2 border-border pl-3 text-muted-foreground">
      {children}
    </blockquote>
  ),
  hr: () => <hr className="my-3 border-border" />,
  pre: ({ children }: Props<"pre">) => (
    <pre className="my-2 overflow-x-auto rounded-md bg-foreground/[0.06] p-2 font-mono text-[12.5px] dark:bg-black/30">
      {children}
    </pre>
  ),
  code: ({ children, className }: Props<"code">) => (
    <code
      className={
        className === undefined
          ? "rounded bg-foreground/[0.08] px-1 font-mono text-[12.5px] dark:bg-black/30"
          : `${className} font-mono`
      }
    >
      {children}
    </code>
  ),
  table: ({ children }: Props<"table">) => (
    <div className="my-2 overflow-x-auto rounded-md border">
      <table className="w-full border-collapse text-left text-sm">
        {children}
      </table>
    </div>
  ),
  th: ({ children }: Props<"th">) => (
    <th className="border-b bg-muted/50 px-2 py-1 font-medium">{children}</th>
  ),
  td: ({ children }: Props<"td">) => (
    <td className="border-b px-2 py-1 align-top">{children}</td>
  ),
  img: ({ src, alt }: Props<"img">) => (
    <img src={src} alt={alt} className="max-w-full" />
  ),
};

/**
 * The notes as React, from the sanitised tree: parsed here, or the tree a
 * worker already parsed (a long note). Loaded lazily: it holds the parser.
 */
export default function MarkdownNotesBody(
  props: { text: string; idPrefix: string } | { hast: Root },
) {
  const hast = "hast" in props ? props.hast : null;
  const text = "hast" in props ? "" : props.text;
  const idPrefix = "hast" in props ? "" : props.idPrefix;
  const content = useMemo(
    () =>
      toJsxRuntime(hast ?? notesToHast(text, idPrefix), {
        Fragment,
        jsx,
        jsxs,
        components: COMPONENTS,
        passKeys: true,
      }) as ReactNode,
    [text, idPrefix, hast],
  );
  return <>{content}</>;
}
