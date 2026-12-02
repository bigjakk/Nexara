import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  SEVERITIES,
  WEEKDAYS,
  buildSchedule,
  newNode,
  nodeError,
  parseSchedule,
  retype,
  typeOf,
  type NodeType,
  type RuleNode,
} from "../lib/match-expression";

const SELECT_CLASS =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

const NODE_TYPES: NodeType[] = [
  "always",
  "all-of",
  "any-of",
  "one-of",
  "field",
  "severity",
  "calendar",
];

interface FieldHints {
  /** The fields a matcher can match on, as Proxmox lists them. */
  fields: readonly string[];
  /** The values Proxmox knows for a field. */
  valuesOf: (field: string) => readonly string[];
}

interface MatchRuleTreeProps extends FieldHints {
  root: RuleNode;
  onChange: (root: RuleNode) => void;
}

/** The root and its sub-rules, each node edited where it stands. */
export function MatchRuleTree({
  root,
  onChange,
  fields,
  valuesOf,
}: MatchRuleTreeProps) {
  return (
    <ul className="space-y-2" aria-label="Match rules">
      <RuleItem
        node={root}
        isRoot
        fields={fields}
        valuesOf={valuesOf}
        onChange={onChange}
        onRemove={() => undefined}
      />
    </ul>
  );
}

function RuleItem({
  node,
  isRoot,
  fields,
  valuesOf,
  onChange,
  onRemove,
}: FieldHints & {
  node: RuleNode;
  isRoot: boolean;
  onChange: (node: RuleNode) => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const error = nodeError(node);
  const id = `rule-${String(node.id)}`;
  const patch = (change: Partial<RuleNode>) => {
    onChange({ ...node, ...change } as RuleNode);
  };
  return (
    <li className="rounded-md border border-border/60 p-3">
      <div className="flex flex-wrap items-center gap-2">
        <select
          aria-label={t("matcher.ruleType")}
          className={`${SELECT_CLASS} w-auto min-w-48`}
          value={typeOf(node)}
          onChange={(e) => {
            onChange(retype(node, e.target.value as NodeType));
          }}
        >
          {NODE_TYPES.map((type) => (
            <option key={type} value={type}>
              {t(`matcher.nodeTypes.${type}`)}
            </option>
          ))}
        </select>
        <div className="flex items-center gap-1.5">
          <Checkbox
            id={`${id}-invert`}
            checked={node.invert}
            onCheckedChange={(v) => {
              patch({ invert: v === true });
            }}
          />
          <Label htmlFor={`${id}-invert`}>{t("matcher.invert")}</Label>
        </div>
        <span className="text-sm text-muted-foreground">
          {t(`matcher.summary.${typeOf(node)}${node.invert ? "Inverted" : ""}`)}
        </span>
        {!isRoot && (
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="ml-auto h-8 w-8 text-muted-foreground hover:text-destructive"
            aria-label={t("matcher.removeRule")}
            onClick={onRemove}
          >
            <Trash2 className="h-4 w-4" />
          </Button>
        )}
      </div>

      {node.kind === "field" && (
        <FieldRule
          node={node}
          id={id}
          fields={fields}
          valuesOf={valuesOf}
          onChange={onChange}
        />
      )}
      {node.kind === "severity" && (
        <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
          {SEVERITIES.map((s) => (
            <div key={s} className="flex items-center gap-1.5">
              <Checkbox
                id={`${id}-${s}`}
                checked={node.severities.includes(s)}
                onCheckedChange={(v) => {
                  onChange({
                    ...node,
                    severities:
                      v === true
                        ? SEVERITIES.filter(
                            (x) => x === s || node.severities.includes(x),
                          )
                        : node.severities.filter((x) => x !== s),
                  });
                }}
              />
              <Label htmlFor={`${id}-${s}`}>{t(`matcher.severities.${s}`)}</Label>
            </div>
          ))}
        </div>
      )}
      {node.kind === "calendar" && (
        <CalendarRule
          schedule={node.schedule}
          id={id}
          onChange={(schedule) => {
            onChange({ ...node, schedule });
          }}
        />
      )}
      {error !== undefined && (
        <p role="alert" className="mt-2 text-xs text-destructive">
          {t(`matcher.errors.${error}`)}
        </p>
      )}

      {node.kind === "group" && (
        <div className="mt-2 space-y-2 border-l border-border/60 pl-3">
          <ul className="space-y-2">
            {node.children.map((child, i) => (
              <RuleItem
                key={child.id}
                node={child}
                isRoot={false}
                fields={fields}
                valuesOf={valuesOf}
                onChange={(next) => {
                  onChange({
                    ...node,
                    children: node.children.map((c, j) => (j === i ? next : c)),
                  });
                }}
                onRemove={() => {
                  onChange({
                    ...node,
                    children: node.children.filter((_, j) => j !== i),
                  });
                }}
              />
            ))}
          </ul>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              onChange({
                ...node,
                children: [...node.children, newNode("field")],
              });
            }}
          >
            <Plus className="h-4 w-4" />
            {t("matcher.addRule")}
          </Button>
        </div>
      )}
    </li>
  );
}

function FieldRule({
  node,
  id,
  fields,
  valuesOf,
  onChange,
}: FieldHints & {
  node: Extract<RuleNode, { kind: "field" }>;
  id: string;
  onChange: (node: RuleNode) => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const [draft, setDraft] = useState("");
  const add = () => {
    const value = draft.trim();
    if (value !== "" && !node.values.includes(value)) {
      onChange({ ...node, values: [...node.values, value] });
    }
    setDraft("");
  };
  return (
    <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-[8rem_1fr_2fr]">
      <select
        aria-label={t("matcher.matchType")}
        className={SELECT_CLASS}
        value={node.match}
        onChange={(e) => {
          onChange({ ...node, match: e.target.value as "exact" | "regex" });
        }}
      >
        <option value="exact">{t("matcher.exact")}</option>
        <option value="regex">{t("matcher.regex")}</option>
      </select>
      <div>
        <Input
          aria-label={t("matcher.field")}
          list={`${id}-fields`}
          placeholder={t("matcher.field")}
          value={node.field}
          onChange={(e) => {
            onChange({ ...node, field: e.target.value });
          }}
        />
        <datalist id={`${id}-fields`}>
          {fields.map((f) => (
            <option key={f} value={f} />
          ))}
        </datalist>
      </div>
      {node.match === "regex" ? (
        <Input
          aria-label={t("matcher.regexValue")}
          placeholder={t("matcher.regexValue")}
          className="font-mono"
          value={node.regex}
          onChange={(e) => {
            onChange({ ...node, regex: e.target.value });
          }}
        />
      ) : (
        <div className="space-y-1.5">
          <div className="flex gap-2">
            <Input
              aria-label={t("matcher.value")}
              list={`${id}-values`}
              placeholder={t("matcher.value")}
              value={draft}
              onChange={(e) => {
                setDraft(e.target.value);
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  add();
                }
              }}
            />
            <datalist id={`${id}-values`}>
              {valuesOf(node.field).map((v) => (
                <option key={v} value={v} />
              ))}
            </datalist>
            <Button type="button" variant="outline" size="sm" onClick={add}>
              {t("matcher.addValue")}
            </Button>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {node.values.map((v) => (
              <span
                key={v}
                className="inline-flex items-center gap-1 rounded bg-muted px-1.5 py-0.5 font-mono text-xs"
              >
                {v}
                <button
                  type="button"
                  aria-label={t("matcher.removeValue", { value: v })}
                  onClick={() => {
                    onChange({
                      ...node,
                      values: node.values.filter((x) => x !== v),
                    });
                  }}
                >
                  <X className="h-3 w-3" />
                </button>
              </span>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

/** A calendar event: the text Proxmox takes, with Proxmox's builder (weekdays and a time range) beside it. */
export function CalendarRule({
  schedule,
  id,
  onChange,
}: {
  schedule: string;
  id: string;
  onChange: (schedule: string) => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const parts = parseSchedule(schedule);
  const rebuild = (change: {
    days?: string[];
    start?: string;
    end?: string;
  }) => {
    const base = parts ?? { days: [...WEEKDAYS], start: "00:00", end: "23:59" };
    onChange(
      buildSchedule(
        change.days ?? base.days,
        change.start ?? base.start,
        change.end ?? base.end,
      ),
    );
  };
  return (
    <div className="mt-2 space-y-2">
      <Input
        aria-label={t("matcher.calendar")}
        className="font-mono"
        placeholder="mon..fri 08:00-18:00"
        value={schedule}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        {WEEKDAYS.map((d) => (
          <div key={d} className="flex items-center gap-1.5">
            <Checkbox
              id={`${id}-${d}`}
              checked={parts?.days.includes(d) ?? false}
              disabled={parts === null}
              onCheckedChange={(v) => {
                if (parts === null) return;
                rebuild({
                  days:
                    v === true
                      ? [...parts.days, d]
                      : parts.days.filter((x) => x !== d),
                });
              }}
            />
            <Label htmlFor={`${id}-${d}`}>{t(`matcher.weekdays.${d}`)}</Label>
          </div>
        ))}
        <Input
          type="time"
          aria-label={t("matcher.timeStart")}
          className="w-28"
          disabled={parts === null}
          value={parts?.start ?? ""}
          onChange={(e) => {
            rebuild({ start: e.target.value });
          }}
        />
        <Input
          type="time"
          aria-label={t("matcher.timeEnd")}
          className="w-28"
          disabled={parts === null}
          value={parts?.end ?? ""}
          onChange={(e) => {
            rebuild({ end: e.target.value });
          }}
        />
      </div>
    </div>
  );
}
