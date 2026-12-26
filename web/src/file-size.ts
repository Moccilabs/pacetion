/** The size of a file for people, such as "860 KB", "2.4 MB" and "5 GB". */
export function fileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kilobytes = Math.round(bytes / 1024);
  if (kilobytes < 1024) return `${kilobytes} KB`;
  let size = bytes / 2 ** 20;
  let unit = "MB";
  for (const larger of ["GB", "TB"]) {
    if (size < 1023.95) break; // which would be 1024 with one digit
    size /= 1024;
    unit = larger;
  }
  return `${size.toFixed(1).replace(/\.0$/, "")} ${unit}`;
}
