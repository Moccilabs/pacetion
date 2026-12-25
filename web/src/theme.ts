import type { User } from "./api/client";

export type Theme = User["theme"];

/** public/theme.js reads it before the first paint. */
const storageKey = "pacetion-theme";

/** An object, because someone may choose the same theme twice. */
export type ThemeChoice = { theme: Theme };

/** The latest choice, until the server has answered it. Whatever comes from the server meanwhile is older. */
let pending: ThemeChoice | undefined;

export function startChoice(choice: ThemeChoice) {
  pending = choice;
  applyTheme(choice.theme);
}

export function endChoice(choice: ThemeChoice) {
  if (pending === choice) pending = undefined;
}

/** Shows the theme of the account, and remembers it for the next time this browser opens the app. */
export function applyTheme(ofAccount: Theme) {
  const theme = pending?.theme ?? ofAccount;
  if (theme === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = theme;
  try {
    localStorage.setItem(storageKey, theme);
  } catch {
    // Storage is turned off. The theme then comes with the account, a moment later.
  }
}
