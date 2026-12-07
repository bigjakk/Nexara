import { useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { everyNodeAtLeast, PVE_NODE_FEATURES } from "@/lib/pve-version";
import { contentChoices, usesVolumeType } from "../lib/content-types";
import { contentSomeNodesDrop } from "../lib/storage-edit";
import {
  STORAGE_CONTENT_OPTIONS,
  STORAGE_CONTENT_SINCE,
  type StorageContentType,
} from "../types/storage";

interface ContentTypePickerProps {
  /** The content types the storage type takes. */
  available: readonly StorageContentType[];
  selected: ReadonlySet<StorageContentType>;
  onToggle: (ct: StorageContentType) => void;
  nodes: readonly { pve_version: string }[] | undefined;
  readOnly?: boolean | undefined;
  /** Whether volume types may be offered; a third-party plugin's selector has none. */
  withVolumeTypes?: boolean;
  /** Volume types the storage type's plugin does not take. */
  excluded?: readonly StorageContentType[] | undefined;
}

/**
 * The content type badges of Add and Edit storage. Volume types (VM disk, VM
 * state, container volume) are offered on request, or when the store uses one
 * already, and only once every node accepts them (ContentTypeSelector.js).
 */
export function ContentTypePicker({
  available,
  selected,
  onToggle,
  nodes,
  readOnly,
  withVolumeTypes = true,
  excluded,
}: ContentTypePickerProps) {
  const [requested, setRequested] = useState(false);
  const inUse = usesVolumeType(selected);
  const offered =
    withVolumeTypes &&
    (inUse ||
      (everyNodeAtLeast(
        (nodes ?? []).map((n) => n.pve_version),
        PVE_NODE_FEATURES.STORAGE_VOLUME_TYPES,
      ) &&
        (available.includes("images") || available.includes("rootdir"))));
  const choices = contentChoices(
    available,
    offered && (requested || inUse),
    excluded,
  );
  const dropped = contentSomeNodesDrop(available, nodes);
  return (
    <div className="space-y-1.5">
      <Label>Content types</Label>
      <div className="flex flex-wrap gap-2">
        {choices.map((ct) => (
          <Badge
            key={ct.value}
            variant={selected.has(ct.value) ? "default" : "outline"}
            className={readOnly ? "" : "cursor-pointer select-none"}
            onClick={
              readOnly
                ? undefined
                : () => {
                    onToggle(ct.value);
                  }
            }
          >
            {ct.label}
          </Badge>
        ))}
      </div>
      {offered && (
        <div className="flex items-center gap-2">
          <Checkbox
            id="storage-volume-types"
            checked={requested || inUse}
            disabled={inUse || readOnly === true}
            onCheckedChange={(checked) => {
              setRequested(checked === true);
            }}
          />
          <Label htmlFor="storage-volume-types" className="text-sm font-normal">
            Volume types
          </Label>
        </div>
      )}
      {dropped.map((ct) => (
        <p key={ct} className="text-xs text-amber-600 dark:text-amber-500">
          Nodes older than {STORAGE_CONTENT_SINCE[ct]} drop{" "}
          {STORAGE_CONTENT_OPTIONS.find((o) => o.value === ct)?.label}.
        </p>
      ))}
    </div>
  );
}
