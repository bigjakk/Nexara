/**
 * Reading an API answer that is a file, fetched with apiFetch because apiClient
 * would decode it as JSON.
 */

/**
 * The file name a Content-Disposition header gives, or "". Only the plain
 * `filename="…"` form is read, which every handler sends, and a name with a path
 * in it is refused: the server sanitises it, and this is the cheap second check.
 */
export function dispositionFilename(header: string | null): string {
  const name = /filename="([^"]+)"/.exec(header ?? "")?.[1] ?? "";
  return /[/\\]|\.\./.test(name) ? "" : name;
}

/** The server's own sentence for a refused download, else `fallback` and the status. */
export async function refusalMessage(
  res: Response,
  fallback: string,
): Promise<string> {
  const body = (await res.json().catch(() => null)) as {
    message?: unknown;
  } | null;
  return typeof body?.message === "string" && body.message !== ""
    ? body.message
    : `${fallback} (HTTP ${String(res.status)}).`;
}
