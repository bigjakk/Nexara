/** The consent banner's size limit: PBS's, on the stored base64 text. */
export const CONSENT_TEXT_MAX = 65536;

/**
 * PBS keeps the consent text base64-encoded, and its own page encodes and
 * decodes it (proxmoxBase64TextArea): the text a person types is UTF-8.
 */
export function encodeConsent(text: string): string {
  const bytes = new TextEncoder().encode(text);
  let binary = "";
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary);
}

/** The text of a stored consent value; a value that is not base64 is shown as stored. */
export function decodeConsent(stored: string): string {
  try {
    const binary = atob(stored);
    return new TextDecoder("utf-8", { fatal: true }).decode(
      Uint8Array.from(binary, (c) => c.charCodeAt(0)),
    );
  } catch {
    return stored;
  }
}
