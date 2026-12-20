import { useTranslation } from "react-i18next";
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
  TAG_ORDERINGS,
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
  const { t } = useTranslation("clusters");
  const select = (
    name: "shape" | "ordering",
    defaultLabel: string,
    options: readonly string[],
    labelOf: (value: string) => string,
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
        {options.map((v) => (
          <SelectItem key={v} value={v}>
            {labelOf(v)}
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
        label={t("tagStyleSettings.tagShape")}
        description={t("tagStyleSettings.howProxmoxsOwnInterfaceShows")}
        htmlFor={fieldId("tag-shape")}
      >
        {select("shape", t("tagStyleSettings.defaultCircle"), TAG_SHAPES, (v) =>
          t(`tagStyleSettings.shape.${v}`),
        )}
      </SettingRow>
      <SettingRow
        label={t("tagStyleSettings.tagOrdering")}
        htmlFor={fieldId("tag-ordering")}
      >
        {select(
          "ordering",
          t("tagStyleSettings.defaultAlphabetical"),
          TAG_ORDERINGS,
          (v) => t(`tagStyleSettings.ordering.${v}`),
        )}
      </SettingRow>
      <SettingRow
        label={t("tagStyleSettings.caseSensitive")}
        description={t("tagStyleSettings.appliesToNewEdits")}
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
        label={t("tagStyleSettings.colorOverrides")}
        description={t("tagStyleSettings.aTagItsBackgroundAnd")}
      >
        {style.colors.map((c, i) => (
          <div key={i} className="flex w-full items-center gap-1.5">
            <Input
              aria-label={t("tagStyleSettings.tagOfOverride", { n: i + 1 })}
              value={c.tag}
              onChange={(e) => {
                setColor(i, "tag", e.target.value);
              }}
              disabled={disabled}
              placeholder="tag01"
            />
            <Input
              aria-label={t("tagStyleSettings.backgroundOfOverride", {
                n: i + 1,
              })}
              value={c.background}
              onChange={(e) => {
                setColor(i, "background", e.target.value);
              }}
              disabled={disabled}
              placeholder="ff0000"
              className="w-24 font-mono"
            />
            <Input
              aria-label={t("tagStyleSettings.textColorOfOverride", {
                n: i + 1,
              })}
              value={c.text}
              onChange={(e) => {
                setColor(i, "text", e.target.value);
              }}
              disabled={disabled}
              placeholder={t("tagStyleSettings.automatic")}
              className="w-24 font-mono"
            />
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-label={t("tagStyleSettings.removeOverride", { n: i + 1 })}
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
          {t("tagStyleSettings.addOverride")}
        </Button>
      </SettingRow>
    </>
  );
}
