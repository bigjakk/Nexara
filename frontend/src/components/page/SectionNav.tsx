import { Fragment, useLayoutEffect, useRef, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { NativeSelect } from "@/components/page/Field";
import { cn } from "@/lib/utils";

export interface SectionNavGroup<T extends string> {
  label: string;
  items: readonly { value: T; label: string }[];
}

interface SectionNavProps<T extends string> {
  groups: readonly SectionNavGroup<T>[];
  value: T;
  /** The link a list entry points at; it replaces the history entry. */
  hrefFor: (value: T) => string;
  /** Called with a value the select offers. */
  onSelect: (value: T) => void;
  navLabel: string;
  selectLabel: string;
  children: ReactNode;
}

/**
 * A page's sections: the list of them in groups beside the one chosen, or a
 * select above it where the page is too narrow for the list. A section keeps
 * its own sub-tabs, so the list is the only level this adds.
 */
export function SectionNav<T extends string>({
  groups,
  value,
  hrefFor,
  onSelect,
  navLabel,
  selectLabel,
  children,
}: SectionNavProps<T>) {
  const rootRef = useRef<HTMLDivElement>(null);
  const shownValue = useRef(value);
  // The list stays pinned while a long section scrolls, so the next one
  // can be picked from far down the last one: open it at its top instead.
  useLayoutEffect(() => {
    if (shownValue.current === value) return;
    shownValue.current = value;
    const root = rootRef.current;
    const scroller = root?.closest("main");
    if (!root || !scroller) return;
    if (
      root.getBoundingClientRect().top < scroller.getBoundingClientRect().top
    ) {
      root.scrollIntoView({ block: "start" });
    }
  }, [value]);

  const known = new Set<string>(
    groups.flatMap((group) => group.items.map((item) => item.value)),
  );

  return (
    // The scroll margin matches the shell's padding around a page.
    <div ref={rootRef} className="@container scroll-mt-4 md:scroll-mt-6">
      <div className="flex flex-col gap-4 @4xl:flex-row @4xl:items-start @4xl:gap-6">
        {/* The groups are parted by a rule, not titled: a title over every
            few sections read as one more section. Each list still carries
            its group's name for a screen reader. */}
        <nav
          aria-label={navLabel}
          className="hidden w-[188px] shrink-0 divide-y @4xl:sticky @4xl:top-0 @4xl:block"
        >
          {groups.map((group) => (
            <ul
              key={group.label}
              aria-label={group.label}
              className="space-y-0.5 py-2 first:pt-0 last:pb-0"
            >
              {group.items.map((item) => {
                const current = item.value === value;
                return (
                  <li key={item.value}>
                    <Link
                      to={hrefFor(item.value)}
                      replace
                      aria-current={current ? "page" : undefined}
                      className={cn(
                        "block rounded-md px-2.5 py-1.5 text-sm transition-colors focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-ring",
                        current
                          ? "bg-primary/10 font-medium text-foreground"
                          : "text-muted-foreground hover:bg-foreground/[0.06] hover:text-foreground",
                      )}
                    >
                      {item.label}
                    </Link>
                  </li>
                );
              })}
            </ul>
          ))}
        </nav>
        <NativeSelect
          aria-label={selectLabel}
          className="@4xl:hidden"
          value={value}
          onChange={(e) => {
            const next = e.target.value;
            if (known.has(next)) onSelect(next as T);
          }}
        >
          {/* The same rule between the groups, where the browser draws one. */}
          {groups.map((group, index) => (
            <Fragment key={group.label}>
              {index > 0 && <hr />}
              {group.items.map((item) => (
                <option key={item.value} value={item.value}>
                  {item.label}
                </option>
              ))}
            </Fragment>
          ))}
        </NativeSelect>
        {/* Keyed on the section: like a tab's content, what one holds (a
            dialog left open, a form half filled) does not carry to the next. */}
        <div key={value} className="min-w-0 flex-1">
          {children}
        </div>
      </div>
    </div>
  );
}
