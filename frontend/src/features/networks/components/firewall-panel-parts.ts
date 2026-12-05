/** Count of a list for a panel's aside: "3 aliases", or nothing while unread. */
export function countLabel(
  count: number | undefined,
  one: string,
  many: string,
): string | undefined {
  if (count === undefined || count === 0) return undefined;
  return `${String(count)} ${count === 1 ? one : many}`;
}

/** The trash button at the end of a row: quiet until it is pointed at. */
export const ROW_DELETE_CLASS =
  "h-8 w-8 text-muted-foreground hover:text-destructive";
/** The edit button beside it. */
export const ROW_EDIT_CLASS = "h-8 w-8 text-muted-foreground";
