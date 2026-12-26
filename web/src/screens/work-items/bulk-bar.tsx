import { type ReactNode, useState } from "react";
import type { Status, WorkItem } from "../../api/client";
import { Button } from "../../components/button";
import { Popover } from "../../components/popover";
import { type Change, useArchive, useBulkChange } from "./changes";
import { AssigneePicker, CyclePicker, DueDatePicker, LabelPicker, PriorityPicker, StatusPicker } from "./pickers";

type BulkBarProps = {
  /** Without a project when the items belong to several: those have no statuses, people or cycles in common. */
  place: { slug: string; project?: string | undefined };
  statuses: Status[];
  items: WorkItem[];
  onClear: () => void;
};

const button = "flex h-[30px] shrink-0 items-center rounded-sm border border-current/20 px-2.5 text-[12px] font-medium disabled:opacity-50";

/** Changes all selected work items at once. They stay selected, so that more can follow. */
export function BulkBar({ place, statuses, items, onClear }: BulkBarProps) {
  const { slug, project } = place;
  const change = useBulkChange(place);
  const archive = useArchive(slug);
  const busy = change.isPending || archive.isPending;
  const pick = (name: string, children: (set: (next: Change) => void) => ReactNode) => (
    <Popover label={`${name} of the selected work items`} trigger={name} triggerClassName={button} disabled={busy}>
      {(close) =>
        children((next) => {
          change.mutate({ items, change: next });
          close();
        })
      }
    </Popover>
  );
  return (
    <div
      role="toolbar"
      aria-label="Selected work items"
      className="sticky bottom-4 z-10 flex min-h-12 flex-wrap items-center gap-2 rounded-lg bg-primary px-4 py-2 text-primary-foreground shadow-toast"
    >
      <p aria-live="polite" className="mr-auto pr-2 text-[13px] font-semibold">
        {items.length} selected
      </p>
      {project &&
        pick("Status", (set) => <StatusPicker statuses={statuses} onPick={(id) => set({ status_id: id })} />)}
      {pick("Priority", (set) => (
        <PriorityPicker onPick={(priority) => set({ priority })} />
      ))}
      {project &&
        pick("Assignee", (set) => <AssigneePicker slug={slug} project={project} onPick={(assignee) => set({ assignee })} />)}
      {pick("Labels", (set) => (
        <SameLabels slug={slug} onPick={(ids) => set({ label_ids: ids })} />
      ))}
      {pick("Due date", (set) => (
        <SameDueDate onPick={(date) => set({ due_date: date })} />
      ))}
      {project &&
        pick("Cycle", (set) => <CyclePicker slug={slug} project={project} onPick={(id) => set({ cycle_id: id })} />)}
      {items.every((item) => item.can_archive) && (
        <button type="button" disabled={busy} onClick={() => archive.mutate(items)} className={button}>
          Archive
        </button>
      )}
      <button type="button" onClick={onClear} className="h-[30px] shrink-0 rounded-sm px-2 text-[12px] font-medium opacity-80 hover:opacity-100">
        Clear
      </button>
    </div>
  );
}

/** All of them get the same labels, so the choice counts only once it is complete. */
function SameLabels({ slug, onPick }: { slug: string; onPick: (ids: string[]) => void }) {
  const [ids, setIds] = useState<string[]>([]);
  return (
    <>
      <LabelPicker slug={slug} values={ids} onChange={setIds} />
      <div className="flex flex-col gap-2 border-t border-border px-2 pt-2 pb-1">
        <p className="text-[12px] text-muted-foreground">These replace the labels they have now.</p>
        <Button size="small" onClick={() => onPick(ids)}>
          {ids.length === 0 ? "Remove all labels" : "Replace labels"}
        </Button>
      </div>
    </>
  );
}

function SameDueDate({ onPick }: { onPick: (date: string | undefined) => void }) {
  return (
    <>
      <DueDatePicker value={undefined} onPick={onPick} />
      <Button variant="ghost" size="small" onClick={() => onPick(undefined)} className="w-full">
        Remove due date
      </Button>
    </>
  );
}
