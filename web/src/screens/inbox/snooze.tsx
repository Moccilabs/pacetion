import { Clock01Icon } from "@hugeicons/core-free-icons";
import { type FormEvent, useState } from "react";
import { ApiError, type Notification, type User } from "../../api/client";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { TextField } from "../../components/field";
import { Icon } from "../../components/icon";
import { Modal, ModalActions } from "../../components/modal";
import { Popover } from "../../components/popover";
import { useToast } from "../../components/toast";
import { browserTimezone, cityOf, momentOf } from "../../timezone";
import { choiceClass } from "../work-items/pickers";
import { useInboxChange } from "./changes";
import { clockTime, snoozeChoices, tomorrowMorning } from "./view";

type Props = { user: User; slug: string; item: Notification; className: string; onSnoozed: () => void };

/** Takes a notification out of the inbox until a time that the user chooses. */
export function Snooze({ user, slug, item, className, onSnoozed }: Props) {
  const change = useInboxChange(slug);
  const toast = useToast();
  const [picking, setPicking] = useState(false);
  const [wall, setWall] = useState("");
  const until = (at: Date) =>
    change.mutate(
      { item, change: { snoozed_until: at.toISOString() } },
      {
        onSuccess: () => {
          setPicking(false);
          toast({ topic: "inbox-snoozed", title: "Snoozed", description: `It comes back ${at.getTime() - Date.now() < 86_400_000 ? "at" : "on"} ${clockTime(at, user.timezone)}, as unread.` });
          onSnoozed();
        },
        onError: (error) => {
          if (!picking) toast({ failed: true, title: "Couldn't snooze it", description: error.message });
        },
      },
    );
  const refused = change.error instanceof ApiError ? change.error.fields.snoozed_until : undefined;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (wall) until(momentOf(wall, user.timezone));
  };
  const timezone = user.timezone || browserTimezone().timezone;
  return (
    <>
      <Popover
        label="Snooze"
        align="right"
        width={240}
        disabled={change.isPending}
        triggerClassName={`${buttonClass({ variant: "outline", size: "small" })} disabled:opacity-50 ${className}`}
        trigger={
          <>
            <Icon icon={Clock01Icon} />
            Snooze
          </>
        }
      >
        {(close) => (
          <>
            {snoozeChoices(user.timezone).map(({ name, at }) => (
              <button
                key={name}
                type="button"
                onClick={() => {
                  close();
                  until(at);
                }}
                className={`${choiceClass} justify-between focus-visible:outline-offset-[-2px]`}
              >
                {name} <span className="text-[13px] text-muted-foreground">{clockTime(at, user.timezone)}</span>
              </button>
            ))}
            <hr className="-mx-1.5 my-1 border-border" />
            <button
              type="button"
              onClick={() => {
                close();
                change.reset();
                setWall(tomorrowMorning(user.timezone));
                setPicking(true);
              }}
              className={`${choiceClass} focus-visible:outline-offset-[-2px]`}
            >
              Pick a time…
            </button>
          </>
        )}
      </Popover>
      {picking && (
        <Modal compact title="Snooze until" description="The notification leaves your inbox and comes back as unread." onClose={() => setPicking(false)}>
          <form onSubmit={submit} noValidate className="flex flex-col gap-5">
            {change.error && !refused && <Alert title="Couldn't snooze it">{change.error.message}</Alert>}
            <TextField
              label="Date and time"
              type="datetime-local"
              value={wall}
              onChange={(event) => setWall(event.target.value)}
              error={refused}
              help={timezone && `The time in ${cityOf(timezone)}.`}
            />
            <ModalActions>
              <Button variant="outline" onClick={() => setPicking(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={change.isPending} disabled={!wall}>
                Snooze
              </Button>
            </ModalActions>
          </form>
        </Modal>
      )}
    </>
  );
}
