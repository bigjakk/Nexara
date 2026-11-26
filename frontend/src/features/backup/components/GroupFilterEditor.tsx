import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type {
  GroupFilterBehavior,
  GroupFilterKind,
  GroupFilterRow,
} from "../lib/sync-job";

const KINDS: readonly GroupFilterKind[] = ["type", "group", "regex"];
const TYPES = ["vm", "ct", "host"] as const;

interface GroupFilterEditorProps {
  rows: GroupFilterRow[];
  onChange: (rows: GroupFilterRow[]) => void;
  /** The source's groups ("vm/101") for the group picker; undefined while read. */
  groups: readonly string[] | undefined;
  /** The groups could not be read: a group is typed instead. */
  groupsFailed: boolean;
}

/**
 * A sync job's Group Filter tab, as PBS's (www/form/GroupFilter.js): include
 * rows, then exclude rows, each a type, a group or a regular expression. With
 * no include row every group is synced.
 */
export function GroupFilterEditor({
  rows,
  onChange,
  groups,
  groupsFailed,
}: GroupFilterEditorProps) {
  const { t } = useTranslation("backup");
  const put = (index: number, row: GroupFilterRow) => {
    onChange(rows.map((r, i) => (i === index ? row : r)));
  };

  const section = (behavior: GroupFilterBehavior) => {
    const own = rows
      .map((row, index) => ({ row, index }))
      .filter(({ row }) => row.behavior === behavior);
    return (
      <div className="space-y-2">
        <h3 className="text-sm font-medium">
          {t(`syncJobs.groupFilter.${behavior}Title`)}
        </h3>
        {own.length === 0 && (
          <p className="text-sm text-muted-foreground">
            {t(`syncJobs.groupFilter.${behavior}None`)}
          </p>
        )}
        {own.map(({ row, index }) => (
          <div key={index} className="flex items-center gap-2">
            <Select
              value={row.kind}
              onValueChange={(next) => {
                const kind = KINDS.find((k) => k === next) ?? "type";
                put(index, { ...row, kind, value: "" });
              }}
            >
              <SelectTrigger
                className="w-32"
                aria-label={t("syncJobs.groupFilter.kind")}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {KINDS.map((kind) => (
                  <SelectItem key={kind} value={kind}>
                    {t(`syncJobs.groupFilter.kinds.${kind}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <div className="min-w-0 flex-1">
              <FilterValue
                row={row}
                groups={groups}
                groupsFailed={groupsFailed}
                onChange={(value) => {
                  put(index, { ...row, value });
                }}
              />
            </div>
            <Button
              variant="ghost"
              size="sm"
              aria-label={t("syncJobs.groupFilter.remove")}
              onClick={() => {
                onChange(rows.filter((_, i) => i !== index));
              }}
            >
              <Trash2 className="h-4 w-4" />
            </Button>
          </div>
        ))}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            onClick={() => {
              onChange([...rows, { behavior, kind: "type", value: "" }]);
            }}
          >
            <Plus className="h-3.5 w-3.5" />
            {t(`syncJobs.groupFilter.${behavior}Add`)}
          </Button>
          <p className="text-xs text-muted-foreground">
            {t(`syncJobs.groupFilter.${behavior}Note`)}
          </p>
        </div>
      </div>
    );
  };

  return (
    <div className="space-y-6">
      {section("include")}
      {section("exclude")}
    </div>
  );
}

/** A row's value: a backup type, one of the source's groups, or the expression. */
function FilterValue({
  row,
  groups,
  groupsFailed,
  onChange,
}: {
  row: GroupFilterRow;
  groups: readonly string[] | undefined;
  groupsFailed: boolean;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation("backup");
  const listId = useId();
  const label = t("syncJobs.groupFilter.value");
  if (row.kind === "type") {
    return (
      <Select value={row.value} onValueChange={onChange}>
        <SelectTrigger aria-label={label}>
          <SelectValue placeholder={t("syncJobs.dialog.pick")} />
        </SelectTrigger>
        <SelectContent>
          {TYPES.map((type) => (
            <SelectItem key={type} value={type}>
              {t(`syncJobs.groupFilter.types.${type}`)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    );
  }
  if (row.kind === "regex") {
    return (
      <Input
        aria-label={label}
        value={row.value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
    );
  }
  // A group is typed, the source's own offered as suggestions, as PBS's group
  // selector takes one it does not list (notFoundIsValid).
  return (
    <>
      <Input
        aria-label={label}
        list={listId}
        value={row.value}
        placeholder="vm/101"
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
      <datalist id={listId}>
        {(groupsFailed ? [] : (groups ?? [])).map((group) => (
          <option key={group} value={group} />
        ))}
      </datalist>
    </>
  );
}
