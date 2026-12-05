/**
 * A guest's tags as Proxmox stores them: separated by `;`, and read on `,`, `;`
 * or a space (its Bulk Action window splits on /[,; ]/). Empty pieces drop out.
 */
export function splitTags(tags: string): string[] {
  return tags.split(/[,; ]/).filter((tag) => tag !== "");
}
