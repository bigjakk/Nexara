import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import DOCS from "virtual:nexara-docs";
import { PageHeader } from "@/components/page/PageHeader";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { nearestScrollBox, scrollToTopWithin } from "@/lib/scroll-within";
import { cn } from "@/lib/utils";
import { DocSection } from "../components/DocSection";
import {
  buildSearchIndex,
  githubRef,
  pickChapter,
  searchGuide,
  type SearchEntry,
  type SearchHit,
} from "../lib/guide";
import type { DocsChapter } from "../lib/model";

let searchIndex: SearchEntry[] | null = null;

/** Built on the first search: most visits never search. */
function getSearchIndex(): SearchEntry[] {
  searchIndex ??= buildSearchIndex(DOCS.chapters);
  return searchIndex;
}

function anchorOf(hash: string): string {
  try {
    return decodeURIComponent(hash.slice(1));
  } catch {
    return hash.slice(1);
  }
}

/** How far down the scroll box the header covers: all of it where it stays put. */
function headerCover(header: HTMLElement | null): number {
  return header !== null && getComputedStyle(header).position === "sticky"
    ? header.offsetHeight
    : 0;
}

/**
 * The Documentation page: docs/admin-guide.md and docs/installation.md as this
 * build shipped them, in chapters (lib/chapters.ts), with search. A page's "?"
 * (components/HelpLink) opens it at the section about that page.
 */
export function DocsPage() {
  const { t } = useTranslation("docs");
  const { chapter: chapterParam } = useParams<{ chapter?: string }>();
  const location = useLocation();
  const navigate = useNavigate();
  const anchor = anchorOf(location.hash);
  const chapter = pickChapter(DOCS, chapterParam, anchor);
  const { data: versionInfo } = useQuery({
    queryKey: ["version"],
    queryFn: () => apiClient.get<{ version: string }>(apiPath`/api/v1/version`),
    staleTime: Infinity,
  });
  const version = versionInfo?.version;
  const [query, setQuery] = useState("");
  const hits = useMemo(
    () =>
      query.trim().length >= 2 ? searchGuide(getSearchIndex(), query) : null,
    [query],
  );
  const pageRef = useRef<HTMLDivElement>(null);
  const headerRef = useRef<HTMLDivElement>(null);
  const shown = chapter !== undefined;

  // The nav sticks below the header, which a long title or a narrow window
  // wraps, so the page carries the header's height as --docs-header. The
  // shell's scroll box gets it as scroll padding while the header covers it:
  // PageDown and Space then page by what shows below it, and a link taking
  // focus stops below it. Every page shares that box, so leaving takes it off.
  useLayoutEffect(() => {
    const page = pageRef.current;
    const header = headerRef.current;
    if (page === null || header === null) return;
    const box = nearestScrollBox(page);
    const observer = new ResizeObserver(() => {
      page.style.setProperty(
        "--docs-header",
        `${String(header.offsetHeight)}px`,
      );
      if (box !== null) {
        box.style.scrollPaddingTop = `${String(headerCover(header))}px`;
      }
    });
    observer.observe(header);
    return () => {
      observer.disconnect();
      if (box !== null) box.style.scrollPaddingTop = "";
    };
  }, [shown]);

  // The address names the chapter shown: an old link's chapter, gone or no
  // longer holding its section, gives way to the one holding the anchor.
  useEffect(() => {
    if (chapter !== undefined && chapterParam !== chapter.id) {
      void navigate(`/docs/${chapter.id}${location.hash}`, { replace: true });
    }
  }, [chapter, chapterParam, location.hash, navigate]);

  // Open at the anchor, or at the top of a chapter just picked, its title in
  // view below the header. Only the page's own scroll box moves
  // (lib/scroll-within). The key changes on every click, so a link to the
  // section already in the address scrolls to it again.
  useEffect(() => {
    const target = anchor === "" ? null : document.getElementById(anchor);
    if (target !== null) {
      scrollToTopWithin(target, 16 + headerCover(headerRef.current));
    } else if (pageRef.current !== null) {
      const box = nearestScrollBox(pageRef.current);
      if (box !== null) box.scrollTop = 0;
    }
  }, [chapter?.id, anchor, location.key]);

  if (chapter === undefined) return null;
  // From md up the header stays at the top of the shell's scroll box while the
  // chapter scrolls under it. -mt-6/-top-6/pt-6 undo the shell's md:p-6, so it
  // also covers the padding above it and its title sits where it did. The
  // article's scroll-mt-4 is the effect's 16px gap, for the scrolls the browser
  // makes itself: to a link taking focus, or to the anchor on a full load.
  return (
    <div ref={pageRef}>
      <div
        ref={headerRef}
        className="pb-6 md:sticky md:-top-6 md:z-10 md:-mt-6 md:bg-background md:pt-6"
      >
        <PageHeader
          title={chapter.title}
          summary={version ? t("summary", { version }) : t("summaryNoVersion")}
        />
      </div>
      <div className="grid gap-6 md:grid-cols-[15rem_minmax(0,1fr)]">
        <aside className="space-y-3 md:sticky md:top-[calc(var(--docs-header)-1.5rem)] md:max-h-[calc(100dvh-8.5rem-var(--docs-header))] md:self-start md:overflow-y-auto md:pr-1">
          <Input
            type="search"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
            }}
            placeholder={t("searchPlaceholder")}
            aria-label={t("searchLabel")}
          />
          {hits !== null ? (
            <SearchResults
              hits={hits}
              query={query.trim()}
              onPick={() => {
                setQuery("");
              }}
            />
          ) : (
            <ChapterNav chapters={DOCS.chapters} current={chapter} />
          )}
        </aside>
        <article
          aria-label={chapter.title}
          className="min-w-0 max-w-3xl text-[15px] [&_*]:scroll-mt-4"
        >
          {chapter.sections.map((section) => (
            <section key={section.slug}>
              <DocSection tree={section.tree} gitRef={githubRef(version)} />
            </section>
          ))}
        </article>
      </div>
    </div>
  );
}

/** The chapters: a list with the open chapter's sections, a picker on a phone. */
function ChapterNav({
  chapters,
  current,
}: {
  chapters: readonly DocsChapter[];
  current: DocsChapter;
}) {
  const { t } = useTranslation("docs");
  const navigate = useNavigate();
  return (
    <>
      <div className="md:hidden">
        <Select
          value={current.id}
          onValueChange={(id) => {
            void navigate(`/docs/${id}`);
          }}
        >
          <SelectTrigger aria-label={t("chapter")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {chapters.map((c) => (
              <SelectItem key={c.id} value={c.id}>
                {c.title}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <nav aria-label={t("chapters")} className="hidden md:block">
        <ul className="space-y-0.5 text-sm">
          {chapters.map((c) => (
            <li key={c.id}>
              <Link
                to={`/docs/${c.id}`}
                aria-current={c.id === current.id ? "page" : undefined}
                className={cn(
                  "block rounded-md px-2 py-1.5 transition-colors",
                  c.id === current.id
                    ? "bg-accent font-medium text-foreground"
                    : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
                )}
              >
                {c.title}
              </Link>
              {c.id === current.id && (
                <ul className="my-1 ml-3 space-y-0.5 border-l pl-2">
                  {c.sections.map((s) => (
                    <li key={s.slug}>
                      <Link
                        to={`/docs/${c.id}#${s.slug}`}
                        className="block rounded px-2 py-1 text-[13px] text-muted-foreground hover:text-foreground"
                      >
                        {s.title}
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </li>
          ))}
        </ul>
      </nav>
    </>
  );
}

function SearchResults({
  hits,
  query,
  onPick,
}: {
  hits: SearchHit[];
  query: string;
  onPick: () => void;
}) {
  const { t } = useTranslation("docs");
  return (
    <div className="space-y-2">
      <p className="px-2 text-xs text-muted-foreground" aria-live="polite">
        {hits.length === 0
          ? t("noResults", { query })
          : t("results", { count: hits.length })}
      </p>
      <ul className="space-y-1">
        {hits.map(({ entry, snippet }) => (
          <li key={`${entry.chapterId}#${entry.slug}`}>
            <Link
              to={`/docs/${entry.chapterId}#${entry.slug}`}
              onClick={onPick}
              className="block rounded-md px-2 py-1.5 hover:bg-accent/60"
            >
              <span className="block text-sm font-medium text-foreground">
                {entry.title}
              </span>
              <span className="block text-xs text-muted-foreground">
                {entry.trail}
              </span>
              {snippet !== "" && (
                <span className="mt-0.5 line-clamp-2 block text-xs text-muted-foreground">
                  {snippet}
                </span>
              )}
            </Link>
          </li>
        ))}
      </ul>
    </div>
  );
}
