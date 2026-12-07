import {
  STORAGE_CONTENT_OPTIONS,
  type StorageContentType,
  type StorageFieldDef,
  type StoragePlugin,
  type StoragePluginProperty,
} from "../types/storage";

/**
 * Settings the Add form draws elsewhere or Proxmox's own panels do (CustomEdit.js
 * reservedFields); "content" comes from the plugin's content metadata.
 */
const RESERVED = new Set([
  "storage",
  "nodes",
  "disable",
  "enable",
  "prune-backups",
  "max-protected-backups",
  "content",
]);

/** "foo_bar-baz" as "Foo Bar Baz": the label of a property with no title (CustomEdit.js). */
function labelOf(key: string): string {
  return key
    .replace(/([-_]|\s)+/g, " ")
    .replace(
      /\w*/g,
      (word) => word.charAt(0).toUpperCase() + word.slice(1).toLowerCase(),
    );
}

function bounds(prop: StoragePropertyBounds): string {
  const parts: string[] = [];
  if (prop.minimum !== undefined)
    parts.push(`at least ${String(prop.minimum)}`);
  if (prop.maximum !== undefined) parts.push(`at most ${String(prop.maximum)}`);
  return parts.length === 0 ? "" : ` (${parts.join(", ")})`;
}

type StoragePropertyBounds = Pick<StoragePluginProperty, "minimum" | "maximum">;

function fieldOf(key: string, prop: StoragePluginProperty): StorageFieldDef {
  const base: StorageFieldDef = {
    key,
    label: prop.title ?? labelOf(key),
    required: !prop.optional,
    ...(prop.fixed ? { fixed: true } : {}),
  };
  const help = (prop.description ?? "") + bounds(prop);
  if (help !== "") base.help = help;
  // Whatever its type, a sensitive value is typed into a password input, sent
  // once, dropped when the dialog closes, and shown no default.
  if (prop.sensitive) return { ...base, type: "password" };
  switch (prop.type) {
    case "boolean":
      // A box left as the schema's default is not sent, as Proxmox's own form
      // leaves it out (CustomEdit.js onGetValues).
      return {
        ...base,
        required: false,
        type: "checkbox",
        deleteEmpty: prop.default !== "1",
        ...(prop.default === "1" ? { defaultValue: "1" } : {}),
      };
    case "integer":
    case "number":
      return {
        ...base,
        type: "number",
        ...(prop.default !== undefined ? { placeholder: prop.default } : {}),
      };
    default:
      if (prop.enum !== undefined && prop.enum.length > 0) {
        return {
          ...base,
          type: "select",
          options: [
            ...(prop.optional ? [{ value: "", label: "Default" }] : []),
            ...prop.enum.map((value) => ({ value, label: value })),
          ],
          ...(prop.default !== undefined ? { defaultValue: prop.default } : {}),
        };
      }
      return {
        ...base,
        type: "text",
        ...(prop.default !== undefined ? { placeholder: prop.default } : {}),
      };
  }
}

/**
 * The form of a third-party storage plugin, from its schema: its settings in
 * the order Proxmox sorts them, without the ones the dialog draws itself, and
 * without a hidden optional one (CustomEdit.js isHidden, on Add).
 */
export function pluginFields(plugin: StoragePlugin): StorageFieldDef[] {
  return Object.entries(plugin.schema)
    .filter(
      ([key, prop]) =>
        !RESERVED.has(key) &&
        // A name a form object already has ("constructor") is no setting.
        !(key in Object.prototype) &&
        !(prop.hidden && prop.optional),
    )
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([key, prop]) => fieldOf(key, prop));
}

/** The content types a plugin supports that the dialog knows how to name, and its defaults. */
export function pluginContent(plugin: StoragePlugin): {
  available: StorageContentType[];
  defaults: StorageContentType[];
} {
  const known = (list: string[]) =>
    STORAGE_CONTENT_OPTIONS.map((o) => o.value).filter((v) => list.includes(v));
  return {
    available: known(plugin.content.supported),
    defaults: known(plugin.content.default),
  };
}
