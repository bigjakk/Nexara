import type { ACMEChallengeSchema } from "@/features/acme/api/acme-queries";

/** The fields a DNS challenge plugin's data takes, from its schema. */
export function getSchemaDataFields(
  schema: ACMEChallengeSchema,
): Array<{ key: string; description: string }> {
  const fields: Array<{ key: string; description: string }> = [];
  const schemaFields = schema.schema?.fields;
  if (!schemaFields) return fields;
  for (const [key, val] of Object.entries(schemaFields)) {
    fields.push({
      key,
      description: val.description ?? key,
    });
  }
  return fields;
}
