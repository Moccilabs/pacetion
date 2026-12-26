import { type FormEvent, useId, useState } from "react";
import type { ListedPage } from "../../api/client";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Modal, ModalActions } from "../../components/modal";
import { SearchField } from "../../components/search-field";
import { useToast } from "../../components/toast";
import { type Place, useMovePage } from "./changes";
import { below, family, find, flat, matching, pathOf, type Spot, treeOf, untitled } from "./tree";

type Props = { place: Place; pages: ListedPage[]; page: ListedPage; onClose: () => void };

/** Stands for the top of the project, which has no ID. */
const top = "top";
const last = "last";

/** Asks where a page goes: below which other one, and between which of those that are there already. */
export function MovePage({ place, pages, page, onClose }: Props) {
  const id = useId();
  const showToast = useToast();
  const move = useMovePage(place, { quiet: true });
  const [typed, setTyped] = useState("");
  const here = page.parent_id ?? top;
  const [parent, setParent] = useState(here);
  const [position, setPosition] = useState<string>();

  const branches = treeOf(pages);
  const along = family(find(branches, page.id));
  const others = pages.filter((one) => !along.has(one.id));
  const search = typed.trim();
  const rows = search
    ? matching(others, search).map((one) => ({ page: one, level: 0, path: pathOf(pages, one.id) }))
    : flat(treeOf(others)).map(({ branch, level }) => ({ page: branch.page, level, path: [] }));

  const row = below(branches, parent === top ? undefined : parent);
  const siblings = row.filter((one) => one.page.id !== page.id);
  const at = row.findIndex((one) => one.page.id === page.id);
  const isHere = at !== -1;
  const now = !isHere || at === row.length - 1 ? last : at === 0 ? "first" : row[at - 1]!.page.id;
  const chosen = position ?? now;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const spot: Spot = { parent: parent === top ? undefined : parent, ...(chosen === "first" ? { first: true } : chosen !== last && { after: chosen }) };
    move.mutate(
      { page, to: () => spot },
      {
        onSuccess: (said) => {
          onClose();
          showToast({ title: "Page moved", description: said! });
        },
      },
    );
  };
  return (
    <Modal title={`Move “${page.title || untitled}”`} description="Pages inside it move along." onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <SearchField label="Search pages" placeholder="Search pages…" search={{ typed, setTyped }} maxLength={255} className="h-9 text-[14px]" />
        <fieldset className="flex max-h-[min(40dvh,320px)] flex-col gap-0.5 overflow-y-auto">
          <legend className="sr-only">Move it below</legend>
          {!search && <Choice name={id} value={top} parent={parent} here={here} onChoose={choose} title="Top of the project" level={0} />}
          {rows.map(({ page: one, level, path }) => (
            <Choice
              key={one.id}
              name={id}
              value={one.id}
              parent={parent}
              here={here}
              onChoose={choose}
              title={one.title || untitled}
              path={path.map(({ title }) => title || untitled).join(" / ")}
              level={level}
            />
          ))}
          {rows.length === 0 && search && <p className="px-2 py-3 text-[13px] text-muted-foreground">No page has this in its title.</p>}
        </fieldset>
        {siblings.length > 0 && (
          <label className="flex items-center gap-3 text-[13px] font-medium">
            Place
            <select value={chosen} onChange={(event) => setPosition(event.target.value)} className="control h-9 min-w-0 flex-1 px-2.5 text-[14px] font-normal">
              <option value="first">At the beginning</option>
              {siblings.slice(0, -1).map(({ page: { id: sibling, title } }) => (
                <option key={sibling} value={sibling}>{`After “${title || untitled}”`}</option>
              ))}
              <option value={last}>At the end</option>
            </select>
          </label>
        )}
        {move.error && <Alert title="Couldn't move the page">{move.error.message}</Alert>}
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={move.isPending} disabled={isHere && chosen === now}>
            Move
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );

  function choose(next: string) {
    setParent(next);
    setPosition(undefined);
  }
}

type ChoiceProps = {
  name: string;
  value: string;
  /** The one that is chosen. */
  parent: string;
  /** Where the page is now. */
  here: string;
  onChoose: (value: string) => void;
  title: string;
  path?: string;
  level: number;
};

function Choice({ name, value, parent, here, onChoose, title, path, level }: ChoiceProps) {
  return (
    <label
      style={{ paddingLeft: 8 + level * 20 }}
      className="flex min-h-8 shrink-0 cursor-pointer items-center gap-2 rounded-md py-1 pr-2 text-[14px] hover:bg-accent has-checked:bg-muted has-checked:font-medium has-focus-visible:outline-2 has-focus-visible:-outline-offset-2 has-focus-visible:outline-ring"
    >
      <input type="radio" name={name} value={value} checked={parent === value} onChange={() => onChoose(value)} className="sr-only" />
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{title}</span>
        {path && <span className="truncate text-[12px] font-normal text-muted-foreground">{path}</span>}
      </span>
      {value === here && <span className="shrink-0 text-[12px] font-normal text-muted-foreground">Here now</span>}
    </label>
  );
}
