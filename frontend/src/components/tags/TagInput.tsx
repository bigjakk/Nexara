import { useId, useState } from "react";
import { X } from "lucide-react";
import { useTranslation } from "react-i18next";
import { useClusterOptions } from "@/features/clusters/api/cluster-options-queries";
import { parseUserTagAccess } from "@/features/clusters/lib/tag-options";
import { splitTags } from "@/lib/tags";
import { keepTagChars, tagsOutsideAllowed } from "@/lib/tag-style";
import { Input } from "@/components/ui/input";

function splitRegistered(v: unknown): string[] {
  if (Array.isArray(v)) return v.map(String);
  return typeof v === "string" ? splitTags(v.replace(/;/g, " ")) : [];
}

/**
 * A guest's tags as Proxmox's editor has them (form/TagEdit.js): chips, and a
 * field that takes only a tag's characters and suggests the cluster's
 * `allowed-tags` that are not set yet. `value` is semicolon-separated. A tag the
 * datacenter's user-tag-access would refuse is warned about, not blocked: a
 * token with Sys.Modify on / may set it.
 */
export function TagInput({
  value,
  original,
  onChange,
  clusterId,
  disabled,
  id,
}: {
  value: string;
  /** The tags the guest has now: setting them again is not a change. */
  original: string;
  onChange: (tags: string) => void;
  clusterId: string;
  disabled?: boolean;
  id?: string;
}) {
  const { t } = useTranslation("vms");
  const fallbackId = useId();
  const inputId = id ?? fallbackId;
  const options = useClusterOptions(clusterId);
  const allowed = options.data?.["allowed-tags"];
  const userAllow = parseUserTagAccess(options.data?.["user-tag-access"]).mode;
  const [draft, setDraft] = useState("");
  const [dropped, setDropped] = useState(false);
  const [focused, setFocused] = useState(false);
  const tags = splitTags(value);

  const commit = (...texts: string[]) => {
    setDraft("");
    const next = [...tags];
    for (const text of texts) {
      const tag = text.trim();
      if (tag !== "" && !next.includes(tag)) next.push(tag);
    }
    if (next.length !== tags.length) onChange(next.join(";"));
  };
  const remove = (tag: string) => {
    onChange(tags.filter((x) => x !== tag).join(";"));
  };
  const type = (text: string) => {
    // A separator ends the tag; a character a tag cannot hold is not taken.
    const pieces = text.split(/[,; ]/);
    const last = pieces.pop() ?? "";
    const kept = keepTagChars(last);
    commit(...pieces.map((p) => keepTagChars(p)));
    setDropped(kept !== last);
    setDraft(kept);
  };
  const suggestions = (allowed ?? [])
    .filter(
      (tag) =>
        !tags.includes(tag) && tag.toLowerCase().includes(draft.toLowerCase()),
    )
    .slice(0, 8);
  const registered = splitRegistered(options.data?.["registered-tags"]);
  const refused = tagsOutsideAllowed(
    value,
    original,
    allowed,
    userAllow,
    registered,
  );

  return (
    <div className="space-y-1.5">
      <Input
        id={inputId}
        value={draft}
        disabled={disabled === true}
        placeholder={t("tagInput.placeholder")}
        onChange={(e) => {
          type(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            commit(draft);
          } else if (e.key === "Backspace" && draft === "" && tags.length > 0) {
            remove(tags[tags.length - 1] ?? "");
          }
        }}
        onFocus={() => {
          setFocused(true);
        }}
        onBlur={() => {
          setFocused(false);
          commit(draft);
        }}
      />
      <div className="flex flex-wrap items-center gap-1">
        {tags.map((tag) => (
          <span
            key={tag}
            className="inline-flex items-center gap-1 rounded-[3px] bg-muted px-1.5 py-px text-[12px]"
          >
            {tag}
            {!disabled && (
              <button
                type="button"
                aria-label={t("tagInput.remove", { tag })}
                className="text-muted-foreground hover:text-foreground"
                onClick={() => {
                  remove(tag);
                }}
              >
                <X className="h-3 w-3" />
              </button>
            )}
          </span>
        ))}
      </div>
      {focused && suggestions.length > 0 && (
        <ul
          aria-label={t("tagInput.suggestions")}
          className="flex flex-wrap gap-1"
        >
          {suggestions.map((tag) => (
            <li key={tag}>
              <button
                type="button"
                className="rounded-[3px] border px-1.5 py-px text-[12px] hover:bg-muted"
                // Keeps the field focused, so the click is not a blur first.
                onMouseDown={(e) => {
                  e.preventDefault();
                  commit(tag);
                }}
              >
                {tag}
              </button>
            </li>
          ))}
        </ul>
      )}
      {dropped && (
        <p className="text-xs text-muted-foreground">{t("tagInput.chars")}</p>
      )}
      {refused.length > 0 && (
        <p className="text-xs text-amber-600 dark:text-amber-500">
          {t("tagInput.outside", { tags: refused.join(", ") })}
        </p>
      )}
    </div>
  );
}
