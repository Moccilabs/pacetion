import { type FormEvent, useState } from "react";
import { ApiError } from "./api/client";

/** The server refuses shorter passwords too. */
export const minPasswordLength = 10;

export type FieldErrors = Record<string, string | undefined>;

/** Returns the message of every empty field. */
export function required(values: Record<string, string>, messages: Record<string, string>): FieldErrors {
  return Object.fromEntries(Object.entries(messages).filter(([name]) => !values[name]?.trim()));
}

/**
 * Collects the errors of a form: the ones found before sending and the ones the
 * server answered. A field's error disappears once the user edits it.
 */
export function useFieldErrors(serverError: Error | null, extra?: FieldErrors) {
  const [local, setLocal] = useState<FieldErrors>({});
  const [edited, setEdited] = useState<{ error: Error | null; names: string[] }>({ error: null, names: [] });

  const fromServer: FieldErrors = { ...(serverError instanceof ApiError && serverError.fields), ...extra };
  // Shown above the form, unless the message already stands at a field.
  const formError = Object.keys(fromServer).length === 0 ? serverError : null;
  if (edited.error === serverError) for (const name of edited.names) delete fromServer[name];
  const errors: FieldErrors = Object.fromEntries(Object.entries({ ...fromServer, ...local }).filter(([, message]) => message));

  return {
    errors,
    formError,
    /** Shows the errors and moves to the first bad field. Returns whether the form can be sent. */
    check(event: FormEvent, found: FieldErrors) {
      setLocal(found);
      const names = Object.keys(found).filter((name) => found[name]);
      const inputs = Array.from((event.currentTarget as HTMLFormElement).elements) as HTMLInputElement[];
      inputs.find((input) => names.includes(input.name))?.focus();
      return names.length === 0;
    },
    clear(name: string) {
      setLocal((current) => ({ ...current, [name]: undefined }));
      setEdited((current) => ({ error: serverError, names: current.error === serverError ? [...current.names, name] : [name] }));
    },
  };
}

/** Checks a password that was typed twice. Returns the message for each of the two fields. */
export function checkNewPassword(values: Record<string, string>, password: string, confirmation: string): FieldErrors {
  if (Array.from(values[password] ?? "").length < minPasswordLength) return { [password]: `Use at least ${minPasswordLength} characters.` };
  return values[password] === values[confirmation] ? {} : { [confirmation]: "The two passwords are not the same." };
}
