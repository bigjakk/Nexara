import { describe, expect, it } from "vitest";
import {
  changedTagsParams,
  parseTagStyle,
  parseUserTagAccess,
  type TagsForm,
} from "./tag-options";

const base: TagsForm = {
  registeredTags: "tag01;tag02",
  mode: "list",
  allowList: "tag01;tag02",
};

describe("changedTagsParams", () => {
  it.each([
    ["nothing changed", base, {}],
    [
      "a mode with a list is a property string, list joined by semicolons",
      { ...base, mode: "existing", allowList: "tag01, tag02 tag03" },
      {
        user_tag_access:
          "user-allow=existing,user-allow-list=tag01;tag02;tag03",
      },
    ],
    [
      "a mode without a list",
      { ...base, mode: "none", allowList: "" },
      { user_tag_access: "user-allow=none" },
    ],
    [
      "leaving list mode keeps the stored list, as Proxmox's editor does",
      { ...base, mode: "none" },
      { user_tag_access: "user-allow=none,user-allow-list=tag01;tag02" },
    ],
    [
      "the default mode with no list clears user-tag-access",
      { ...base, mode: "", allowList: "" },
      { delete: "user-tag-access" },
    ],
    [
      "emptied registered tags are cleared",
      { ...base, registeredTags: "" },
      { delete: "registered-tags" },
    ],
    [
      "both cleared",
      { ...base, registeredTags: "", mode: "", allowList: "" },
      { delete: "registered-tags,user-tag-access" },
    ],
  ] as [string, TagsForm, object][])("%s", (_n, cur, want) => {
    expect(changedTagsParams(cur, base)).toEqual(want);
  });
});

describe("parseUserTagAccess", () => {
  it.each([
    [{ "user-allow": "list", "user-allow-list": ["a", "b"] }, "list", "a;b"],
    ["user-allow=existing,user-allow-list=a;b", "existing", "a;b"],
    [undefined, "", ""],
  ])("%j", (v, mode, allowList) => {
    expect(parseUserTagAccess(v)).toEqual({ mode, allowList });
  });
});

describe("changedTagsParams: tag style", () => {
  const styled = (v: unknown): TagsForm => ({
    ...base,
    tagStyle: parseTagStyle(v),
  });
  // PVE's read is an object (case-sensitive as 1/0); the editor's order is kept.
  it.each([
    [
      "Dense and one colour override",
      styled(undefined),
      {
        ...base,
        tagStyle: {
          ...parseTagStyle(undefined),
          shape: "dense",
          colors: [{ tag: "tag01", background: "ff0000", text: "" }],
        },
      },
      { tag_style: "shape=dense,color-map=tag01:ff0000" },
    ],
    [
      "back to the defaults deletes it",
      styled({ shape: "dense", "case-sensitive": 1 }),
      styled(undefined),
      { delete: "tag-style" },
    ],
    [
      "a stored ordering survives a shape edit",
      styled({ ordering: "config" }),
      {
        ...base,
        tagStyle: { ...parseTagStyle({ ordering: "config" }), shape: "full" },
      },
      { tag_style: "shape=full,ordering=config" },
    ],
  ] as [string, TagsForm, TagsForm, object][])("%s", (_n, orig, cur, want) => {
    expect(changedTagsParams(cur, orig)).toEqual(want);
  });
});
