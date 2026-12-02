import { useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useNotifyMatcher,
  useNotifyMatcherFields,
  useNotifyMatcherFieldValues,
  useNotifyTargets,
  useSaveMatcher,
  type NotifySource,
} from "../api/notify-queries";
import {
  SEVERITIES,
  newFlatRule,
  type FlatMatcher,
  type FlatRule,
  type MatchKind,
  ExpressionError,
} from "../lib/match-expression";
import {
  checkMatcherValues,
  matcherCreateBody,
  matcherUpdateBody,
  matcherValuesOf,
  newMatcherValues,
  type MatcherErrorCode,
  type MatcherValues,
} from "../lib/matcher-form";
import { CalendarRule, MatchRuleTree } from "./MatchRuleTree";

/** What the dialog is open for: a new matcher, or one by name. */
export type MatcherTarget = { mode: "create" } | { mode: "edit"; name: string };

interface MatcherDialogProps {
  source: NotifySource;
  target: MatcherTarget;
  onClose: () => void;
}

const SELECT_CLASS =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/**
 * Add or edit a notification matcher as Proxmox's editor does: General, Match
 * Rules and Targets to Notify. Where every node has matcher expressions the
 * rules are the expression's tree, and an existing matcher opens through
 * migrate-to-expression; elsewhere they are the flat match-* options. Mounted
 * only while open.
 */
export function MatcherDialog({ source, target, onClose }: MatcherDialogProps) {
  const { t } = useTranslation("proxmox-notifications");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>
            {target.mode === "edit"
              ? t("matcher.editTitle", { name: target.name })
              : t("matcher.addTitle")}
          </DialogTitle>
          <DialogDescription>{t("matcher.help")}</DialogDescription>
        </DialogHeader>
        {target.mode === "edit" ? (
          <EditMatcher source={source} name={target.name} onClose={onClose} />
        ) : (
          <MatcherForm
            source={source}
            name={null}
            opened={null}
            digest=""
            onClose={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditMatcher({
  source,
  name,
  onClose,
}: {
  source: NotifySource;
  name: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const query = useNotifyMatcher(source, name, source.caps.expressions);
  const { opened, generation } = usePinnedRead(query);
  const values = useMemo(() => {
    if (opened === null) return null;
    try {
      return matcherValuesOf(opened, source.caps.expressions);
    } catch (e) {
      return e instanceof ExpressionError ? e : null;
    }
  }, [opened, source.caps.expressions]);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <p role="alert" className="text-sm text-destructive">
        {describeError(query.error) || t("matcher.readFailed")}
      </p>
    ) : (
      <Skeleton className="h-48 w-full" />
    );
  }
  if (values === null || values instanceof ExpressionError) {
    return (
      <p role="alert" className="text-sm text-destructive">
        {t("matcher.unsupported", {
          reason: values instanceof ExpressionError ? values.message : "",
        })}
      </p>
    );
  }
  return (
    <MatcherForm
      key={generation}
      source={source}
      name={name}
      opened={values}
      digest={opened.digest ?? ""}
      onClose={onClose}
    />
  );
}

function MatcherForm({
  source,
  name,
  opened,
  digest,
  onClose,
}: {
  source: NotifySource;
  name: string | null;
  opened: MatcherValues | null;
  digest: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const save = useSaveMatcher(source);
  const settle = useSaveOutcome();
  const targets = useNotifyTargets(source);
  const fieldsQuery = useNotifyMatcherFields(source, true);
  const valuesQuery = useNotifyMatcherFieldValues(source, true);
  const [newName, setNewName] = useState("");
  const [values, setValues] = useState<MatcherValues>(
    () => opened ?? newMatcherValues(source.caps.expressions),
  );
  const [problems, setProblems] = useState<MatcherErrorCode[]>([]);
  const [failure, setFailure] = useState("");
  const [stale, setStale] = useState(false);
  const sending = useRef(false);
  const isCreate = name === null;

  const fields = useMemo(
    () => (fieldsQuery.data ?? []).map((f) => f.name),
    [fieldsQuery.data],
  );
  const valuesOf = (field: string) =>
    (valuesQuery.data ?? [])
      .filter((v) => v.field === field)
      .map((v) => v.value);
  const known = new Set((targets.data ?? []).map((tg) => tg.name));

  const onSave = () => {
    if (sending.current || stale) return;
    const found = checkMatcherValues(isCreate, newName.trim(), values);
    setProblems(found);
    setFailure("");
    if (found.length > 0) return;
    const body =
      opened === null
        ? matcherCreateBody(newName.trim(), values)
        : matcherUpdateBody(opened, values, digest);
    if (opened !== null && Object.keys(body).length === 0) {
      onClose();
      return;
    }
    sending.current = true;
    const sent = save.mutateAsync({ name, body });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("matcher.saving", { name: name ?? newName.trim() }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409 && !isCreate) {
          setStale(true);
        } else {
          setFailure(describeError(err) || t("endpoint.saveFailed"));
        }
      },
    });
  };

  const toggleTarget = (target: string, on: boolean) => {
    setValues((v) => ({
      ...v,
      targets: on
        ? [...v.targets, target]
        : v.targets.filter((x) => x !== target),
    }));
  };
  // A target the matcher names that Proxmox no longer has stays listed, flagged.
  const listed = [
    ...(targets.data ?? []),
    ...values.targets
      .filter((n) => !known.has(n))
      .map((n) => ({ name: n, type: "-", comment: t("matcher.missingTarget") })),
  ];

  return (
    <form
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onSave();
      }}
      className="space-y-4"
    >
      <Tabs defaultValue="general">
        <TabsList>
          <TabsTrigger value="general">{t("matcher.general")}</TabsTrigger>
          <TabsTrigger value="rules">{t("matcher.rules")}</TabsTrigger>
          <TabsTrigger value="targets">{t("matcher.targets")}</TabsTrigger>
        </TabsList>
        <TabsContent value="general" className="space-y-3 pt-3">
          <div className="space-y-1.5">
            <Label htmlFor="matcher-name">{t("matcher.name")}</Label>
            {isCreate ? (
              <Input
                id="matcher-name"
                value={newName}
                aria-invalid={problems.includes("name")}
                onChange={(e) => {
                  setNewName(e.target.value);
                }}
              />
            ) : (
              <p id="matcher-name" className="py-1.5 font-mono text-sm">
                {name}
              </p>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Checkbox
              id="matcher-enable"
              checked={values.enable}
              onCheckedChange={(v) => {
                setValues((x) => ({ ...x, enable: v === true }));
              }}
            />
            <Label htmlFor="matcher-enable">{t("endpoint.enable")}</Label>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="matcher-comment">{t("endpoint.comment")}</Label>
            <Input
              id="matcher-comment"
              value={values.comment}
              onChange={(e) => {
                setValues((x) => ({ ...x, comment: e.target.value }));
              }}
            />
          </div>
        </TabsContent>
        <TabsContent value="rules" className="space-y-3 pt-3">
          {values.rules.shape === "tree" ? (
            <MatchRuleTree
              root={values.rules.tree}
              fields={fields}
              valuesOf={valuesOf}
              onChange={(tree) => {
                setValues((x) => ({ ...x, rules: { shape: "tree", tree } }));
              }}
            />
          ) : (
            <FlatRules
              flat={values.rules.flat}
              fields={fields}
              valuesOf={valuesOf}
              onChange={(flat) => {
                setValues((x) => ({ ...x, rules: { shape: "flat", flat } }));
              }}
            />
          )}
          {!source.caps.expressions && (
            <p className="text-xs text-muted-foreground">
              {t("matcher.flatOnly")}
            </p>
          )}
        </TabsContent>
        <TabsContent value="targets" className="pt-3">
          <ul className="divide-y rounded-md border border-border/60">
            {listed.map((tg) => (
              <li key={tg.name} className="flex items-center gap-3 px-3 py-2">
                <Checkbox
                  id={`matcher-target-${tg.name}`}
                  checked={values.targets.includes(tg.name)}
                  onCheckedChange={(v) => {
                    toggleTarget(tg.name, v === true);
                  }}
                />
                <Label
                  htmlFor={`matcher-target-${tg.name}`}
                  className="flex flex-1 flex-wrap gap-x-3"
                >
                  <span className="font-medium">{tg.name}</span>
                  <span className="text-muted-foreground">{tg.type}</span>
                  <span className="text-muted-foreground">{tg.comment}</span>
                </Label>
              </li>
            ))}
          </ul>
        </TabsContent>
      </Tabs>

      {problems.length > 0 && (
        <ul role="alert" className="space-y-0.5 text-sm text-destructive">
          {problems.map((p) => (
            <li key={p}>{t(`matcher.errors.${p}`)}</li>
          ))}
        </ul>
      )}
      {stale && (
        <p role="alert" className="text-sm text-destructive">
          {t("endpoint.stale")}
        </p>
      )}
      {failure !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {failure}
        </p>
      )}
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button type="submit" disabled={save.isPending || stale}>
          {save.isPending
            ? t("common:saving")
            : isCreate
              ? t("common:add")
              : t("common:save")}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** The flat match-* options: Proxmox's editor without expressions. */
function FlatRules({
  flat,
  fields,
  valuesOf,
  onChange,
}: {
  flat: FlatMatcher;
  fields: readonly string[];
  valuesOf: (field: string) => readonly string[];
  onChange: (flat: FlatMatcher) => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const mode = `${flat.invert ? "not" : ""}${flat.mode}`;
  const setRule = (i: number, rule: FlatRule) => {
    onChange({
      ...flat,
      rules: flat.rules.map((r, j) => (j === i ? rule : r)),
    });
  };
  return (
    <div className="space-y-3">
      <div className="space-y-1.5">
        <Label htmlFor="matcher-mode">{t("matcher.matchIf")}</Label>
        <select
          id="matcher-mode"
          className={SELECT_CLASS}
          value={mode}
          onChange={(e) => {
            const v = e.target.value;
            onChange({
              ...flat,
              invert: v.startsWith("not"),
              mode: v.endsWith("any") ? "any" : "all",
            });
          }}
        >
          <option value="all">{t("matcher.mode.all")}</option>
          <option value="any">{t("matcher.mode.any")}</option>
          <option value="notall">{t("matcher.mode.notall")}</option>
          <option value="notany">{t("matcher.mode.notany")}</option>
        </select>
      </div>
      <ul className="space-y-2">
        {flat.rules.map((rule, i) => (
          <li key={rule.id} className="rounded-md border border-border/60 p-3">
            <div className="flex flex-wrap items-center gap-2">
              <select
                aria-label={t("matcher.ruleType")}
                className={`${SELECT_CLASS} w-auto min-w-40`}
                value={rule.kind}
                onChange={(e) => {
                  setRule(i, {
                    ...newFlatRule(e.target.value as MatchKind),
                    id: rule.id,
                  });
                }}
              >
                <option value="field">{t("matcher.nodeTypes.field")}</option>
                <option value="severity">
                  {t("matcher.nodeTypes.severity")}
                </option>
                <option value="calendar">
                  {t("matcher.nodeTypes.calendar")}
                </option>
              </select>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="ml-auto h-8 w-8 text-muted-foreground hover:text-destructive"
                aria-label={t("matcher.removeRule")}
                onClick={() => {
                  onChange({
                    ...flat,
                    rules: flat.rules.filter((_, j) => j !== i),
                  });
                }}
              >
                <Trash2 className="h-4 w-4" />
              </Button>
            </div>
            {rule.kind === "field" && (
              <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-[8rem_1fr_2fr]">
                <select
                  aria-label={t("matcher.matchType")}
                  className={SELECT_CLASS}
                  value={rule.match}
                  onChange={(e) => {
                    setRule(i, {
                      ...rule,
                      match: e.target.value as "exact" | "regex",
                    });
                  }}
                >
                  <option value="exact">{t("matcher.exact")}</option>
                  <option value="regex">{t("matcher.regex")}</option>
                </select>
                <Input
                  aria-label={t("matcher.field")}
                  list="matcher-flat-fields"
                  placeholder={t("matcher.field")}
                  value={rule.field}
                  onChange={(e) => {
                    setRule(i, { ...rule, field: e.target.value });
                  }}
                />
                <Input
                  aria-label={
                    rule.match === "regex"
                      ? t("matcher.regexValue")
                      : t("matcher.valuesComma")
                  }
                  placeholder={
                    rule.match === "regex"
                      ? t("matcher.regexValue")
                      : t("matcher.valuesComma")
                  }
                  list={`matcher-flat-values-${String(rule.id)}`}
                  value={rule.value}
                  onChange={(e) => {
                    setRule(i, { ...rule, value: e.target.value });
                  }}
                />
                <datalist id={`matcher-flat-values-${String(rule.id)}`}>
                  {valuesOf(rule.field).map((v) => (
                    <option key={v} value={v} />
                  ))}
                </datalist>
              </div>
            )}
            {rule.kind === "severity" && (
              <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
                {SEVERITIES.map((s) => (
                  <div key={s} className="flex items-center gap-1.5">
                    <Checkbox
                      id={`flat-${String(rule.id)}-${s}`}
                      checked={rule.severities.includes(s)}
                      onCheckedChange={(v) => {
                        setRule(i, {
                          ...rule,
                          severities: SEVERITIES.filter((x) =>
                            x === s ? v === true : rule.severities.includes(x),
                          ),
                        });
                      }}
                    />
                    <Label htmlFor={`flat-${String(rule.id)}-${s}`}>
                      {t(`matcher.severities.${s}`)}
                    </Label>
                  </div>
                ))}
              </div>
            )}
            {rule.kind === "calendar" && (
              <CalendarRule
                schedule={rule.schedule}
                id={`flat-${String(rule.id)}`}
                onChange={(schedule) => {
                  setRule(i, { ...rule, schedule });
                }}
              />
            )}
          </li>
        ))}
      </ul>
      <datalist id="matcher-flat-fields">
        {fields.map((f) => (
          <option key={f} value={f} />
        ))}
      </datalist>
      <Button
        type="button"
        variant="outline"
        size="sm"
        onClick={() => {
          onChange({ ...flat, rules: [...flat.rules, newFlatRule("field")] });
        }}
      >
        <Plus className="h-4 w-4" />
        {t("matcher.addRule")}
      </Button>
    </div>
  );
}
