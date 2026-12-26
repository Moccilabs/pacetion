import { Spinner } from "../components/button";

/** Keeps the place of Clerk's form while that loads. */
export function Waiting() {
  return (
    <output aria-label="Loading" className="flex h-[260px] items-center justify-center rounded-lg border border-border text-muted-foreground">
      <Spinner size={24} />
    </output>
  );
}
