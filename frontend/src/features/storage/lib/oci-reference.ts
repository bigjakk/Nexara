// Proxmox's parseReference (storage/TemplateView.js): the repository, then an
// optional tag. A typed `repo:tag` is split into the two fields.
const REPO_WITH_TAG_PATTERN =
  /^((?:[a-zA-Z\d](?:[a-zA-Z\d-]*[a-zA-Z\d])?(?:\.(?:[a-zA-Z\d](?:[a-zA-Z\d-]*[a-zA-Z\d])?))*(?::\d+)?\/)?[a-z\d]+(?:(?:[._]|__|-+)[a-z\d]+)*(?:\/[a-z\d]+(?:(?:[._]|__|-+)[a-z\d]+)*)*)(?::(\w[\w.-]{0,127}))?$/;

/** Splits a typed `repo:tag`; null when the text is not a repository reference. */
export function splitOCIReference(
  value: string,
): { repo: string; tag: string } | null {
  const m = REPO_WITH_TAG_PATTERN.exec(value);
  if (!m?.[1]) return null;
  return { repo: m[1], tag: m[2] ?? "" };
}
