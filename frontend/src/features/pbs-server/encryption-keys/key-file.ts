/** PBS's check of an uploaded key file: JSON, an object, with `data`. */
export function keyFileProblem(text: string): "json" | "data" | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return "json";
  }
  return typeof parsed === "object" &&
    parsed !== null &&
    !Array.isArray(parsed) &&
    "data" in parsed
    ? null
    : "data";
}
