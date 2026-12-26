/** Others see the cursor of a person in one of these, with white letters. */
const colors = ["#7c3aed", "#15803d", "#1d4ed8", "#c2410c", "#be185d", "#0f766e", "#a16207", "#b91c1c"] as const;

/** The color belongs to the person, so it is the same on every page. */
export const colorOf = (userId: string) => colors[Array.from(userId).reduce((sum, character) => sum + character.charCodeAt(0), 0) % colors.length]!;
