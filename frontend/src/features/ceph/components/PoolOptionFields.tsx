import type { ReactNode } from "react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  minSizeWarning,
  suggestedMinSize,
  type PoolForm,
  type PoolFormErrors,
} from "../lib/pool-options";

interface PoolOptionFieldsProps {
  idPrefix: string;
  form: PoolForm;
  onChange: (next: PoolForm) => void;
  errors: PoolFormErrors;
  /** An erasure pool's size and rule come from its profile: shown, not edited. */
  erasure: boolean;
  /** The cluster's CRUSH rules by name; none loaded leaves a text field. */
  rules: readonly string[];
}

const AUTOSCALE_MODES = ["warn", "on", "off"] as const;

/**
 * The settings Proxmox's Ceph pool window shares between Create and Edit
 * (ceph/Pool.js): Size, Min. Size, the autoscaler mode, the CRUSH rule, the PG
 * counts and the two targets. A size change moves Min. Size as Proxmox does.
 */
export function PoolOptionFields({
  idPrefix,
  form,
  onChange,
  errors,
  erasure,
  rules,
}: PoolOptionFieldsProps) {
  const set = (patch: Partial<PoolForm>) => {
    onChange({ ...form, ...patch });
  };
  const id = (name: string) => `${idPrefix}-${name}`;
  const warning = minSizeWarning(form.size, form.minSize);
  const ruleChoices =
    form.crushRule === "" || rules.includes(form.crushRule)
      ? rules
      : [form.crushRule, ...rules];

  return (
    <div className="grid grid-cols-2 gap-4">
      <Field id={id("size")} label="Size" error={errors.size}>
        <Input
          id={id("size")}
          type="number"
          min={2}
          max={7}
          value={form.size}
          disabled={erasure}
          onChange={(e) => {
            const minSize = suggestedMinSize(e.target.value);
            set({
              size: e.target.value,
              ...(minSize === undefined ? {} : { minSize }),
            });
          }}
        />
      </Field>
      <Field
        id={id("min-size")}
        label="Min. size"
        error={errors.minSize}
        warning={warning}
      >
        <Input
          id={id("min-size")}
          type="number"
          min={1}
          max={7}
          value={form.minSize}
          onChange={(e) => {
            set({ minSize: e.target.value });
          }}
        />
      </Field>
      <Field id={id("autoscale")} label="PG autoscaler mode">
        <Select
          value={form.autoscaleMode}
          onValueChange={(v) => {
            set({ autoscaleMode: v });
          }}
        >
          <SelectTrigger id={id("autoscale")}>
            <SelectValue placeholder="Select..." />
          </SelectTrigger>
          <SelectContent>
            {AUTOSCALE_MODES.map((mode) => (
              <SelectItem key={mode} value={mode}>
                {mode}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </Field>
      <Field id={id("rule")} label="CRUSH rule" error={errors.crushRule}>
        {erasure || ruleChoices.length === 0 ? (
          <Input
            id={id("rule")}
            value={form.crushRule}
            disabled={erasure}
            onChange={(e) => {
              set({ crushRule: e.target.value });
            }}
          />
        ) : (
          <Select
            value={form.crushRule}
            onValueChange={(v) => {
              set({ crushRule: v });
            }}
          >
            <SelectTrigger id={id("rule")}>
              <SelectValue placeholder="Select..." />
            </SelectTrigger>
            <SelectContent>
              {ruleChoices.map((rule) => (
                <SelectItem key={rule} value={rule}>
                  {rule}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </Field>
      <Field
        id={id("pg-num")}
        label="# of PGs"
        error={errors.pgNum}
        hint={
          form.autoscaleMode === "on"
            ? "The autoscaler may change this again."
            : undefined
        }
      >
        <Input
          id={id("pg-num")}
          type="number"
          min={1}
          max={32768}
          value={form.pgNum}
          onChange={(e) => {
            set({ pgNum: e.target.value });
          }}
        />
      </Field>
      <Field
        id={id("pg-num-min")}
        label="Min. # of PGs"
        error={errors.pgNumMin}
      >
        <Input
          id={id("pg-num-min")}
          type="number"
          min={0}
          max={32768}
          placeholder="0"
          value={form.pgNumMin}
          onChange={(e) => {
            set({ pgNumMin: e.target.value });
          }}
        />
      </Field>
      <Field
        id={id("target-ratio")}
        label="Target ratio"
        error={errors.targetRatio}
        hint="Takes precedence over the target size."
      >
        <Input
          id={id("target-ratio")}
          type="number"
          min={0}
          step="any"
          placeholder="0.0"
          value={form.targetRatio}
          onChange={(e) => {
            set({ targetRatio: e.target.value });
          }}
        />
      </Field>
      <Field
        id={id("target-size")}
        label="Target size (GiB)"
        error={errors.targetSizeGiB}
      >
        <Input
          id={id("target-size")}
          type="number"
          min={0}
          step="any"
          placeholder="0"
          value={form.targetSizeGiB}
          onChange={(e) => {
            set({ targetSizeGiB: e.target.value });
          }}
        />
      </Field>
    </div>
  );
}

function Field({
  id,
  label,
  error,
  warning,
  hint,
  children,
}: {
  id: string;
  label: string;
  error?: string | undefined;
  warning?: string | undefined;
  hint?: string | undefined;
  children: ReactNode;
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {error !== undefined && (
        <p className="text-xs text-destructive">{error}</p>
      )}
      {warning !== undefined && (
        <p className="text-xs text-amber-600 dark:text-amber-500">{warning}</p>
      )}
      {hint !== undefined && (
        <p className="text-xs text-muted-foreground">{hint}</p>
      )}
    </div>
  );
}
