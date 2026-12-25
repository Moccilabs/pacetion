import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { SlugAvailability } from "./api/client";
import { slugAvailabilityQuery } from "./api/queries";

export const slugProblems: Record<NonNullable<SlugAvailability["reason"]>, string> = {
  invalid: "Use 2 to 48 lowercase letters, numbers and single hyphens.",
  reserved: "This URL is reserved. Choose another one.",
  taken: "This URL is already taken. Choose another one.",
};

/** Asks the server about the slug once the user stops typing. Undefined while unknown. */
export function useSlugAvailability(slug: string): SlugAvailability | undefined {
  const [settled, setSettled] = useState(slug);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(slug), 300);
    return () => clearTimeout(timer);
  }, [slug]);
  const { data } = useQuery({ ...slugAvailabilityQuery(settled), enabled: settled !== "", staleTime: 5_000 });
  return data?.slug === slug ? data : undefined;
}
