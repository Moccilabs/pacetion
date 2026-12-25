// Applies the theme of the last user of this browser before the first paint. The app
// writes the value (src/theme.ts) once it knows the account.
try {
  const theme = localStorage.getItem("pacetion-theme");
  if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
} catch {
  // Storage is turned off. The app applies the theme when the account has loaded.
}
