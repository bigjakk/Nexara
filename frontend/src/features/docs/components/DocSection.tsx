import {
  createContext,
  memo,
  useContext,
  useMemo,
  type ComponentProps,
  type JSX,
  type ReactNode,
} from "react";
import type { Root } from "hast";
import {
  toJsxRuntime,
  type Components,
  type ExtraProps,
} from "hast-util-to-jsx-runtime";
import { Link2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Fragment, jsx, jsxs } from "react/jsx-runtime";
import { Link } from "react-router-dom";
import { cn } from "@/lib/utils";
import { linkTarget } from "../lib/guide";

/**
 * What the elements read when they render, not when the tree is made: the
 * tree is rendered once, and a new ref (the version arrives after the page)
 * re-renders the links instead of remounting the section.
 */
const SectionContext = createContext({ gitRef: "master", linkLabel: "" });

const HEADING = {
  h2: { box: "mt-12 mb-3", text: "text-xl font-semibold tracking-tight" },
  h3: { box: "mt-8 mb-2", text: "text-base font-semibold" },
  h4: { box: "mt-6 mb-2", text: "text-sm font-semibold" },
  h5: { box: "mt-5 mb-1.5", text: "text-sm font-medium" },
  h6: { box: "mt-5 mb-1.5", text: "text-sm font-medium text-muted-foreground" },
} as const;

type HeadingTag = keyof typeof HEADING;

const LINK_CLASS =
  "font-medium text-primary underline-offset-4 hover:underline";

type Props<Tag extends keyof JSX.IntrinsicElements> = ComponentProps<Tag> &
  ExtraProps;

/**
 * The heading with its anchor link beside it, outside the heading, so a
 * screen reader's list of headings reads the titles alone.
 */
function heading(Tag: HeadingTag) {
  return function DocHeading({ id, children }: Props<HeadingTag>) {
    const { linkLabel } = useContext(SectionContext);
    return (
      <div className={cn("group", HEADING[Tag].box)}>
        <Tag id={id} className={cn("inline", HEADING[Tag].text)}>
          {children}
        </Tag>
        {id !== undefined && (
          <Link
            to={{ hash: id }}
            aria-label={linkLabel}
            className="ml-2 inline-flex align-middle text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
          >
            <Link2 className="h-3.5 w-3.5" aria-hidden="true" />
          </Link>
        )}
      </div>
    );
  };
}

function DocLink({ href, children }: Props<"a">) {
  const { gitRef } = useContext(SectionContext);
  const target = linkTarget(href, gitRef);
  if (target === null) return <>{children}</>;
  return "to" in target ? (
    <Link to={target.to} className={LINK_CLASS}>
      {children}
    </Link>
  ) : (
    <a
      href={target.href}
      target="_blank"
      rel="noopener noreferrer"
      className={LINK_CLASS}
    >
      {children}
    </a>
  );
}

const COMPONENTS: Partial<Components> = {
  // A section starts at its `##`: a stray `#` must not become a second page title.
  h1: heading("h2"),
  h2: heading("h2"),
  h3: heading("h3"),
  h4: heading("h4"),
  h5: heading("h5"),
  h6: heading("h6"),
  a: DocLink,
  p: ({ children }: Props<"p">) => (
    <p className="my-3 leading-relaxed">{children}</p>
  ),
  ul: ({ children }: Props<"ul">) => (
    <ul className="my-3 list-disc space-y-1 pl-5">{children}</ul>
  ),
  ol: ({ children, start }: Props<"ol">) => (
    <ol start={start} className="my-3 list-decimal space-y-1 pl-5">
      {children}
    </ol>
  ),
  li: ({ children }: Props<"li">) => (
    <li className="leading-relaxed">{children}</li>
  ),
  blockquote: ({ children }: Props<"blockquote">) => (
    <blockquote className="my-4 border-l-2 border-border pl-4 text-muted-foreground">
      {children}
    </blockquote>
  ),
  hr: () => <hr className="my-8 border-border" />,
  table: ({ children }: Props<"table">) => (
    <div className="my-4 overflow-x-auto rounded-md border">
      <table className="w-full border-collapse text-left text-sm">
        {children}
      </table>
    </div>
  ),
  th: ({ children }: Props<"th">) => (
    <th className="border-b bg-muted/50 px-3 py-2 align-bottom font-medium">
      {children}
    </th>
  ),
  td: ({ children }: Props<"td">) => (
    <td className="border-b px-3 py-2 align-top">{children}</td>
  ),
  // The block's code keeps the block's size; inline code is smaller.
  pre: ({ children }: Props<"pre">) => (
    <pre className="my-4 overflow-x-auto rounded-md bg-muted p-3 text-[13px] leading-relaxed [&>code]:bg-transparent [&>code]:p-0 [&>code]:text-[1em]">
      {children}
    </pre>
  ),
  // A long path in a sentence wraps rather than widening a phone's page; a
  // block's code keeps its lines (white-space: pre) and scrolls instead.
  code: ({ children }: Props<"code">) => (
    <code className="rounded bg-muted px-1 py-0.5 font-mono text-[0.85em] break-words">
      {children}
    </code>
  ),
};

/**
 * One `##` section of a doc, from the HTML tree the build made of it
 * (lib/model.ts): headings carry GitHub's anchors, links are resolved, raw
 * HTML is gone. Memoized, as its tree never changes: typing a search does not
 * render the chapter again.
 */
export const DocSection = memo(function DocSection({
  tree,
  gitRef,
}: {
  tree: Root;
  /** The repository ref a link to another file opens on GitHub at. */
  gitRef: string;
}) {
  const { t } = useTranslation("docs");
  const linkLabel = t("linkToSection");
  const context = useMemo(() => ({ gitRef, linkLabel }), [gitRef, linkLabel]);
  const content = useMemo(
    () =>
      toJsxRuntime(tree, {
        Fragment,
        jsx,
        jsxs,
        components: COMPONENTS,
        passKeys: true,
      }) as ReactNode,
    [tree],
  );
  return <SectionContext value={context}>{content}</SectionContext>;
});
