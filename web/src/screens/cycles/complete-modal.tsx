import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { api, type Cycle } from "../../api/client";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField, TextField } from "../../components/field";
import { Modal, ModalActions } from "../../components/modal";
import { useToast } from "../../components/toast";
import { useFieldErrors } from "../../form";
import { count } from "../../time";
import { reload } from "../work-items/changes";
import { fullDate } from "../work-items/view";
import { checkCycle } from "./cycle-modal";
import { addDays, daysBetween, nextDays } from "./days";
import { type Place, useCycleProgress } from "./progress";

/** "Sprint 16" after "Sprint 15", also when that one comes later than `name`. Empty without a number to go on from. */
export function nextName(name: string, cycles: Pick<Cycle, "name">[]): string {
  const [, words, number] = /^(.*?)(\d{1,9})$/.exec(name) ?? [];
  if (words === undefined || number === undefined) return "";
  const numbers = cycles.map((cycle) => (cycle.name.startsWith(words) && /^\d{1,9}$/.test(cycle.name.slice(words.length)) ? Number(cycle.name.slice(words.length)) : 0));
  return `${words}${String(Math.max(Number(number), ...numbers) + 1).padStart(number.length, "0")}`;
}

/** The cycles that can take the rest, the next one first. */
export function targetsOf(cycle: Cycle, cycles: Cycle[]): Cycle[] {
  const open = cycles.filter(({ id, state }) => id !== cycle.id && state !== "completed").toSorted((a, b) => a.starts_on.localeCompare(b.starts_on));
  return [...open.filter((other) => other.starts_on > cycle.starts_on), ...open.filter((other) => other.starts_on <= cycle.starts_on)];
}

type Goal = "cycle" | "new_cycle" | "none";

type CompleteCycleModalProps = {
  place: Place;
  cycle: Cycle;
  /** All of the project, or those that could be loaded before `error`. */
  cycles: Cycle[];
  error: Error | null;
  today: string;
  onClose: () => void;
};

/** Asks where the work items go that are not completed, and says how many they are. */
export function CompleteCycleModal({ place, cycle: listed, cycles, error, today, onClose }: CompleteCycleModalProps) {
  const { slug, project } = place;
  const queryClient = useQueryClient();
  const toast = useToast();
  // The numbers follow what others do while this is open.
  const cycle = useCycleProgress(place, listed.id).data?.cycle ?? listed;
  const rest = cycle.total - cycle.completed.count;
  const targets = targetsOf(cycle, cycles);
  const [targetId, setTargetId] = useState(targets[0]?.id);
  const [goal, setGoal] = useState<Goal>(targetId ? "cycle" : "new_cycle");
  const [next, setNext] = useState(() => ({ name: nextName(listed.name, cycles), ...nextDays(cycles, today, daysBetween(listed.starts_on, listed.ends_on)) }));
  const target = targets.find(({ id }) => id === targetId);
  // Nobody else decides where the rest goes: a cycle that is gone leaves the choice open.
  const isOpen = rest > 0 && goal === "cycle" && !target;

  const complete = useMutation({
    mutationFn: async () => {
      const leftovers =
        rest === 0
          ? { to: "nothing" as const } // if there is something by now, the server refuses and the choice shows
          : goal === "none"
            ? { to: goal }
            : goal === "cycle"
              ? { to: goal, cycle_id: target!.id }
              : { to: goal, new_cycle: { ...next, name: next.name.trim() } };
      return (await api.POST("/api/v1/workspaces/{slug}/projects/{project}/cycles/{cycle}/complete", { params: { path: { slug, project: project.id, cycle: cycle.id } }, body: { version: cycle.version, leftovers } })).data!;
    },
    onSuccess: async ({ moved, moved_to: to }) => {
      await reload(queryClient, slug);
      const items = count(moved, "work item");
      toast({
        title: `${cycle.name} completed`,
        description: moved === 0 ? "Nothing was left to move." : to ? `${items} moved to ${to.name}.` : `${items} ${moved === 1 ? "is" : "are"} in no cycle now.`,
      });
      onClose();
    },
    // What stands here may be why: the cycle has changed, or the one that was chosen is gone.
    onError: () => void reload(queryClient, slug),
  });
  const { errors, formError, check, clear } = useFieldErrors(complete.error);

  // Not when it was this user, as long as the rest of the page is loading.
  if (cycle.state === "completed" && !complete.isPending && !complete.isSuccess) {
    return (
      <Modal compact title={`${cycle.name} is completed`} description={`${cycle.completed_by?.name ?? "Someone"} has already completed this cycle. Nothing has changed since then.`} onClose={onClose}>
        <ModalActions>
          <Button onClick={onClose}>Close</Button>
        </ModalActions>
      </Modal>
    );
  }

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (isOpen) return;
    if (check(event, rest > 0 && goal === "new_cycle" ? checkCycle(next) : {})) complete.mutate();
  };
  const field = (name: keyof typeof next) => ({
    name,
    value: next[name],
    error: errors[name],
    onChange: (event: { target: { value: string } }) => {
      setNext((current) => ({ ...current, [name]: event.target.value }));
      clear(name);
      if (name === "starts_on") clear("ends_on");
    },
  });
  const option = (value: Goal, title: string, description: string, more?: ReactNode) => (
    <Option checked={goal === value} onChoose={() => setGoal(value)} title={title} description={description}>
      {more}
    </Option>
  );
  const last = [cycle, ...targets].reduce((day, { ends_on: end }) => (end > day ? end : day), "");
  const isNext = next.starts_on === addDays(last, 1) && next.ends_on !== "" && daysBetween(next.starts_on, next.ends_on) === daysBetween(cycle.starts_on, cycle.ends_on);
  const them = rest === 1 ? "it" : "them";

  return (
    <Modal title={`Complete ${cycle.name}?`} description={described(cycle, rest)} onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && <Alert title="Couldn't complete the cycle">{formError.message}</Alert>}
        {error && rest > 0 && <Alert title="Couldn't load all the other cycles">{error.message}</Alert>}
        {rest > 0 && (
          <fieldset className="flex flex-col gap-2.5">
            <legend className="sr-only">Where the rest goes</legend>
            {targets.length > 0 &&
              option(
                "cycle",
                target ? `Move to ${target.name}` : "Move to another cycle",
                target ? `${target.state === "upcoming" ? "Starts" : "Started"} ${fullDate(target.starts_on)}` : "The one you had chosen is not open any more",
                (targets.length > 1 || !target) && (
                  <SelectField label="Cycle" value={target?.id ?? ""} onChange={(event) => setTargetId(event.target.value)}>
                    {!target && <option value="">Choose a cycle</option>}
                    {targets.map(({ id, name }) => (
                      <option key={id} value={id}>
                        {name}
                      </option>
                    ))}
                  </SelectField>
                ),
              )}
            {option(
              "new_cycle",
              "Move to a new cycle",
              next.name.trim() && next.starts_on ? `${next.name.trim()}, ${isNext ? "same length, starts right after" : `starts ${fullDate(next.starts_on)}`}` : "You choose its name and days",
              <>
                <TextField label="Name" autoComplete="off" maxLength={80} {...field("name")} />
                <div className="flex flex-col gap-4 sm:flex-row sm:gap-3">
                  <TextField type="date" label="Starts" min="1970-01-01" max="9999-12-31" {...field("starts_on")} />
                  <TextField type="date" label="Ends" min={next.starts_on || "1970-01-01"} max="9999-12-31" {...field("ends_on")} />
                </div>
              </>,
            )}
            {option("none", `Take ${them} out of cycles`, rest === 1 ? `It stays in ${project.name} with its status` : `They stay in ${project.name} with their status`)}
          </fieldset>
        )}
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" disabled={isOpen} loading={complete.isPending}>
            Complete cycle
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}

/** "11 of 24 work items are done. Choose where the other 13 go." */
function described({ total, completed: { count: done } }: Cycle, rest: number): string {
  if (total === 0) return "It has no work items. Its numbers stay as they are now.";
  if (rest === 0) return `${total === 1 ? "Its work item is" : `All ${total} work items are`} done. Its numbers stay as they are now.`;
  if (total === 1) return "Its work item is not done. Choose where it goes.";
  return `${done} of ${count(total, "work item")} ${done === 1 ? "is" : "are"} done. Choose where the ${done > 0 ? "other " : ""}${rest === 1 ? "one goes" : `${rest} go`}.`;
}

type OptionProps = { checked: boolean; onChoose: () => void; title: string; description: string; /** More to decide, once it is chosen. */ children: ReactNode };

function Option({ checked, onChoose, title, description, children }: OptionProps) {
  const id = useId();
  return (
    <div className={`rounded-md border ${checked ? "border-foreground" : "border-border"}`}>
      <label htmlFor={id} className="flex cursor-pointer items-center gap-3 px-3.5 py-[13px]">
        <input
          id={id}
          type="radio"
          name="leftovers"
          checked={checked}
          onChange={onChoose}
          className="size-4 shrink-0 cursor-pointer appearance-none rounded-full border border-input bg-background outline-none checked:border-foreground checked:bg-foreground checked:shadow-[inset_0_0_0_3px_var(--background)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        />
        <span className="flex min-w-0 flex-col gap-0.5 text-[14px] leading-[normal] font-medium break-words">
          {title}
          <span className="text-[13px] font-normal text-muted-foreground">{description}</span>
        </span>
      </label>
      {checked && children && <div className="flex flex-col gap-4 px-3.5 pb-3.5">{children}</div>}
    </div>
  );
}
