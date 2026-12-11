import { useEffect, useState } from "react";

/**
 * Whether the namespace picked in a view was listed since it was picked and no
 * longer is. One a Move has just named, which PBS is still creating, was never
 * listed, so it is not gone. `key` names the pick (null for none).
 */
export function useNamespaceGone(key: string | null, listed: boolean): boolean {
  const [seen, setSeen] = useState<string | null>(null);
  useEffect(() => {
    if (key !== null && listed) setSeen(key);
  }, [key, listed]);
  return key !== null && !listed && seen === key;
}
