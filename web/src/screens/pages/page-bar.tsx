import { StarIcon } from "@hugeicons/core-free-icons";
import { Link } from "@tanstack/react-router";
import { Avatar } from "../../components/avatar";
import { Icon } from "../../components/icon";
import { type Place, useFavorite } from "./changes";
import { PageMenu } from "./menu";
import { usePages } from "./panel";
import { pathOf, untitled } from "./tree";

type Props = {
  place: Place;
  id: string;
  /** As somebody types it here. */
  title: string;
  canEdit: boolean;
  /** Whether everything is saved, for those who can change something. */
  state: string | undefined;
  others: { id: string; name: string }[];
};

/** The line above a page: where it is, whether it is saved, who else is here, and what can be done with it. */
export function PageBar({ place, id, title, canEdit, state, others }: Props) {
  const { pages } = usePages(place);
  const favorite = useFavorite(place.slug);
  const page = pages.find((one) => one.id === id);
  const isFavorite = page?.favorite === true;
  return (
    <div className="flex h-[52px] shrink-0 items-center gap-2 border-b border-border px-4 md:pl-6">
      <nav aria-label="Where this page is" className="min-w-0 flex-1 text-[13px]">
        <ol className="flex min-w-0 items-center">
          {pathOf(pages, id).map((above) => (
            <li key={above.id} className="hidden min-w-0 shrink-2 items-center text-muted-foreground md:flex">
              <Link to="/$slug/pages/$page" params={{ slug: place.slug, page: above.id }} className="truncate rounded-sm hover:text-foreground">
                {above.title || untitled}
              </Link>
              <span aria-hidden className="shrink-0 px-2">
                /
              </span>
            </li>
          ))}
          <li aria-current="page" className="min-w-0 truncate font-medium">
            {title || untitled}
          </li>
        </ol>
      </nav>
      {state && <span className="shrink-0 text-[12px] text-muted-foreground">{state}</span>}
      <Others people={others} />
      {page && (
        <>
          <button
            type="button"
            aria-label="Favorite"
            aria-pressed={isFavorite}
            title={isFavorite ? "Remove from favorites" : "Add to favorites"}
            onClick={() => favorite.mutate({ id, favorite: !isFavorite })}
            className={`hidden size-8 shrink-0 items-center justify-center rounded-md hover:bg-accent sm:flex ${isFavorite ? "text-warning [&_path]:fill-current" : "text-muted-foreground"}`}
          >
            <Icon icon={StarIcon} />
          </button>
          <PageMenu
            place={place}
            pages={pages}
            page={page}
            canEdit={canEdit}
            current={id}
            triggerClassName="flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent"
          />
        </>
      )}
    </div>
  );
}

/** Everyone else who has the page open. */
function Others({ people }: { people: Props["others"] }) {
  if (people.length === 0) return null;
  const shown = people.slice(0, 4);
  return (
    <ul aria-label="Also here" className="flex shrink-0 pl-1.5">
      {shown.map(({ id, name }) => (
        <li key={id} title={name} className="-ml-1.5 rounded-full border-2 border-violet bg-background">
          <Avatar id={id} name={name} size={26} />
          <span className="sr-only">{name}</span>
        </li>
      ))}
      {people.length > shown.length && <li className="ml-1.5 self-center text-[12px] text-muted-foreground">+{people.length - shown.length}</li>}
    </ul>
  );
}
