import type { ApiPath } from "@/lib/api-path";

/** Saves `text` as a file the browser downloads under `name`. */
export function saveTextFile(name: string, text: string): void {
  const url = URL.createObjectURL(
    new Blob([text], { type: "text/plain;charset=utf-8" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

/**
 * Starts a download the browser streams to disk, from a path that needs no
 * Authorization header: a one-use ticket the server minted (see
 * handlers/download_ticket.go). The file never passes through the page's memory.
 */
export function startDownload(path: ApiPath): void {
  const a = document.createElement("a");
  a.href = path;
  a.download = "";
  document.body.appendChild(a);
  a.click();
  a.remove();
}
