import { useMemo } from "react";

import { Input } from "@/components/ui/input";

import type { AccessUser } from "../api/access-queries";

interface Props {
  id: string;
  value: string;
  onChange: (fullTokenId: string) => void;
  /** The users list with its tokens (full=1), which the section already reads. */
  users: readonly AccessUser[] | undefined;
  placeholder?: string;
}

/**
 * The token field of Add permission: every token the cluster's users own, as
 * "user@realm!name" suggestions. Typing stays free: a token the list does not
 * show (one made a moment ago) is still a token to grant to.
 */
export function TokenPicker({
  id,
  value,
  onChange,
  users,
  placeholder,
}: Props) {
  const options = useMemo(
    () =>
      (users ?? [])
        .flatMap((u) => u.tokens ?? [])
        .map((t) => `${t.userid}!${t.tokenid}`)
        .sort(),
    [users],
  );
  const listId = `${id}-tokens`;
  return (
    <>
      <Input
        id={id}
        list={listId}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        placeholder={placeholder}
        autoComplete="off"
        required
      />
      <datalist id={listId}>
        {options.map((token) => (
          <option key={token} value={token} />
        ))}
      </datalist>
    </>
  );
}
