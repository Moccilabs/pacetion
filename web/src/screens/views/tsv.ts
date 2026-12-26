/** Keeps a spreadsheet from running a value as a formula. The same as in the files that the server writes. */
export const neutralize = (value: string) => (/^'*[=+\-@\t\r\n]/.test(value) ? `'${value}` : value);

/** A tab or a new line would begin another cell. */
const cellOf = (value: string) => {
  const safe = neutralize(value.replaceAll(/[\t\r\n]+/g, " "));
  // Spreadsheets take a cell that begins with a quotation mark for a quoted one.
  return safe.startsWith('"') ? `"${safe.replaceAll('"', '""')}"` : safe;
};

/** Rows for a spreadsheet. */
export const toTsv = (rows: string[][]) => rows.map((row) => row.map(cellOf).join("\t")).join("\n");
