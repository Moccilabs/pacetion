import { ApiError } from "../../api/client";
import type { FieldErrors } from "../../form";

/** The identifier as it will be stored, while someone types it. */
export const cleanIdentifier = (typed: string) =>
  typed
    .replace(/[^A-Za-z0-9]/g, "")
    .slice(0, 6)
    .toUpperCase();

/** "Website redesign" gives WEB. Empty for a name in another script: then people choose one themselves. */
export function suggestIdentifier(name: string): string {
  const letters = name
    .normalize("NFD")
    .replace(/[^A-Za-z0-9 ]/g, "")
    .replace(/^[^A-Za-z]+/, "");
  const first = letters.split(" ")[0]!;
  const suggestion = cleanIdentifier(first.length < 3 ? letters : first).slice(0, 3);
  return suggestion.length < 2 ? "" : suggestion;
}

/** What is wrong with the name and identifier of a project, by field. */
export function checkProject({ name, identifier }: { name: string; identifier: string }): FieldErrors {
  return {
    ...(!name.trim() && { name: "Enter a name." }),
    ...(!/^[A-Z][A-Z0-9]{1,5}$/.test(identifier) && { identifier: "Use 2 to 6 letters and numbers, starting with a letter." }),
  };
}

/** What only the server knows, in words that fit below the fields. */
export function projectMessages(error: unknown): FieldErrors | undefined {
  if (!(error instanceof ApiError)) return undefined;
  if (error.code === "identifier_taken") return { identifier: "Another project uses or used it." };
  return error.fields.lead_id ? { lead_id: "This person can't lead projects any more. Choose someone else." } : undefined;
}
