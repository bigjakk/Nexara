import { Plus, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { SettingRow } from "@/components/page/Settings";
import {
  TAG_ORDERING_DEFAULT_LABEL,
  TAG_ORDERINGS,
  TAG_SHAPE_DEFAULT_LABEL,
  TAG_SHAPES,
  type TagStyleForm,
} from "../../lib/tag-options";

/**
 * Proxmox's Tag Style Override (dc/OptionView.js): how Proxmox's own
 * interface draws and orders tags, and colours of its own for some. Nexara
 * shows tags as text, so none of it changes Nexara.
 */
export function TagStyleSettings({
  style,
  onChange,
  fieldId,
  disabled,
}: {
  style: TagStyleForm;
  onChange: (style: TagStyleForm) => void;
  fieldId: (name: string) => string;
  disabled: boolean;
}) {
  const select = (
    name: "shape" | "ordering",
    defaultLabel: string,
    options: readonly (readonly [string, string])[],
  ) => (
    <Select
      value={style[name] || "__default__"}
      onValueChange={(v) => {
        onChange({ ...style, [name]: v === "__default__" ? "" : v });
      }}
      disabled={disabled}
    >
      <SelectTrigger id={fieldId(`tag-${name}`)}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="__default__">{defaultLabel}</SelectItem>
        {options.map(([v, label]) => (
          <SelectItem key={v} value={v}>
            {label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
  const setColor = (
    index: number,
    key: "tag" | "background" | "text",
    value: string,
  ) => {
    onChange({
      ...style,
      colors: style.colors.map((c, i) =>
        i === index ? { ...c, [key]: value } : c,
      ),
    });
  };
  return (
    <>
      <SettingRow
        label="Tag shape"
        description="How Proxmox's own interface shows tags."
        htmlFor={fieldId("tag-shape")}
      >
        {select("shape", TAG_SHAPE_DEFAULT_LABEL, TAG_SHAPES)}
      </SettingRow>
      <SettingRow label="Tag ordering" htmlFor={fieldId("tag-ordering")}>
        {select("ordering", TAG_ORDERING_DEFAULT_LABEL, TAG_ORDERINGS)}
      </SettingRow>
      <SettingRow
        label="Case-sensitive"
        description="Applies to new edits."
        htmlFor={fieldId("tag-case-sensitive")}
      >
        <Switch
          id={fieldId("tag-case-sensitive")}
          checked={style.caseSensitive}
          onCheckedChange={(v) => {
            onChange({ ...style, caseSensitive: v });
          }}
          disabled={disabled}
        />
      </SettingRow>
      <SettingRow
        label="Color overrides"
        description="A tag, its background and, optionally, its text color, as RRGGBB."
      >
        {style.colors.map((c, i) => (
          <div key={i} className="flex w-full items-center gap-1.5">
            <Input
              aria-label={`Tag of override ${String(i + 1)}`}
              value={c.tag}
              onChange={(e) => {
                setColor(i, "tag", e.target.value);
              }}
              disabled={disabled}
              placeholder="tag01"
            />
            <Input
              aria-label={`Background of override ${String(i + 1)}`}
              value={c.background}
              onChange={(e) => {
                setColor(i, "background", e.target.value);
              }}
              disabled={disabled}
              placeholder="ff0000"
              className="w-24 font-mono"
            />
            <Input
              aria-label={`Text color of override ${String(i + 1)}`}
              value={c.text}
              onChange={(e) => {
                setColor(i, "text", e.target.value);
              }}
              disabled={disabled}
              placeholder="Automatic"
              className="w-24 font-mono"
            />
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-label={`Remove override ${String(i + 1)}`}
              disabled={disabled}
              onClick={() => {
                onChange({
                  ...style,
                  colors: style.colors.filter((_, j) => j !== i),
                });
              }}
            >
              <X className="h-4 w-4" />
            </Button>
          </div>
        ))}
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled}
          onClick={() => {
            onChange({
              ...style,
              colors: [...style.colors, { tag: "", background: "", text: "" }],
            });
          }}
        >
          <Plus className="mr-1.5 h-4 w-4" />
          Add override
        </Button>
      </SettingRow>
    </>
  );
}
