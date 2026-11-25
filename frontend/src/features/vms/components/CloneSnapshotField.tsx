import { Field, NativeSelect } from "@/components/page/Field";
import type { CloneSource } from "../lib/useCloneSource";

interface CloneSnapshotFieldProps {
  id: string;
  source: CloneSource;
  full: boolean;
}

/** A container's Snapshot select, shown when there is a choice to make. */
export function CloneSnapshotField({
  id,
  source,
  full,
}: CloneSnapshotFieldProps) {
  const { isCT, running, snapNames, snapname, setSnapChoice } = source;
  if (!isCT || (!running && snapNames.length === 0)) return null;
  return (
    <Field
      label="Snapshot"
      htmlFor={id}
      warning={
        running &&
        full &&
        snapname === "" &&
        "A running container can be cloned in full only from a snapshot. Take one first."
      }
    >
      <NativeSelect
        id={id}
        value={snapname}
        onChange={(e) => {
          setSnapChoice(e.target.value);
        }}
      >
        {!running && <option value="">current</option>}
        {snapNames.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </NativeSelect>
    </Field>
  );
}
