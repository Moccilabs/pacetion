import { MoreHorizontalIcon } from "@hugeicons/core-free-icons";
import { useState } from "react";
import { createPortal } from "react-dom";
import type { ListedPage } from "../../api/client";
import { Icon } from "../../components/icon";
import { Menu, MenuItem } from "../../components/menu";
import { type Place, useArchivePage, useCopyPageLink, useFavorite, useNewPage } from "./changes";
import { MovePage } from "./move";
import { family, find, treeOf, untitled } from "./tree";

type Props = {
  place: Place;
  /** All pages of the project. */
  pages: ListedPage[];
  page: ListedPage;
  /** Whether the user may change the pages here. */
  canEdit: boolean;
  /** The page that is open now. */
  current?: string | undefined;
  triggerClassName: string;
};

/** What can be done with one page. */
export function PageMenu({ place, pages, page, canEdit, current, triggerClassName }: Props) {
  const [isMoving, setMoving] = useState(false);
  const newPage = useNewPage(place);
  const favorite = useFavorite(place.slug);
  const copyLink = useCopyPageLink(place.slug);
  const archive = useArchivePage(place, (id) => current !== undefined && family(find(treeOf(pages), id)).has(current));
  const { id, title } = page;
  return (
    <>
      <Menu label={`Actions for ${title || untitled}`} width={218} triggerClassName={triggerClassName} trigger={<Icon icon={MoreHorizontalIcon} />}>
        {canEdit && (
          <MenuItem disabled={newPage.isPending} onClick={() => newPage.mutate(id)}>
            New page inside
          </MenuItem>
        )}
        <MenuItem onClick={() => favorite.mutate({ id, favorite: !page.favorite })}>{page.favorite ? "Remove from favorites" : "Add to favorites"}</MenuItem>
        {canEdit && <MenuItem onClick={() => setMoving(true)}>Move…</MenuItem>}
        <MenuItem onClick={() => void copyLink(id)}>Copy link</MenuItem>
        {canEdit && (
          <MenuItem disabled={archive.isPending} onClick={() => archive.mutate(page)}>
            Archive
          </MenuItem>
        )}
      </Menu>
      {/* Not next to the menu: a narrower window hides the list of pages, and would hide it, too. */}
      {isMoving && createPortal(<MovePage place={place} pages={pages} page={page} onClose={() => setMoving(false)} />, document.body)}
    </>
  );
}
