/** The size of a file for people, such as "860 KB" and "2.4 MB". */
export function fileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kilobytes = Math.round(bytes / 1024);
  if (kilobytes < 1024) return `${kilobytes} KB`;
  return `${(bytes / (1 << 20)).toFixed(1).replace(/\.0$/, "")} MB`;
}
