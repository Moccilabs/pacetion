import { createContext, type ReactNode, use, useMemo } from "react";
import { pictureUrl } from "../api/files";
import { usePictures } from "../api/queries";

const Pictures = createContext<ReadonlyMap<string, string>>(new Map());

/** Knows the pictures of the people in a workspace, for every Avatar below it. */
export function PicturesProvider({ slug, children }: { slug: string; children: ReactNode }) {
  const { pages } = usePictures(slug);
  const urls = useMemo(() => new Map(pages?.flatMap(({ items }) => items.map(({ user_id: user, picture_id: picture }) => [user, pictureUrl(slug, picture)] as const))), [pages, slug]);
  return <Pictures value={urls}>{children}</Pictures>;
}

/** Where the picture of someone is. Undefined without one. */
export const usePicture = (userId: string): string | undefined => use(Pictures).get(userId);
