import { BulbIcon, Mail01Icon, ReloadIcon, SlackIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, type NotificationSettings, type User, type Workspace } from "../../api/client";
import { loadAgain } from "../../api/load-again";
import { notificationSettingsQuery } from "../../api/queries";
import { Button, Spinner } from "../../components/button";
import { Alert } from "../../components/feedback";
import { Checkbox } from "../../components/field";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Switch } from "../../components/switch";
import { useToast } from "../../components/toast";
import { useAccessCheck } from "../members/table-parts";
import { Card, SettingsPage } from "./settings-page";

type Kind = NotificationSettings["kinds"][number]["kind"];
/** Where notifications can go besides the inbox. Each of them can be off as a whole. */
type Outside = "email" | "slack";
type Channel = "in_app" | Outside;
/** One thing that the user turned on or off: a channel as a whole, or one kind in one channel. */
type Choice = { on: boolean } & ({ kind: Kind; channel: Channel } | { kind?: never; channel: Outside });

const kinds: Record<Kind, { title: string; description: string }> = {
  mention: { title: "Mentions", description: "Someone @mentions you" },
  assignment: { title: "Assigned to me", description: "A work item is assigned to you" },
  status: { title: "Status changes", description: "On items you follow" },
  comment: { title: "New comments", description: "On items you follow" },
  due_date: { title: "Due date reminders", description: "At 9:00 the day before something is due" },
  cycle: { title: "Cycle reminders", description: "At 9:00 the day before a cycle ends" },
};
const channels: Record<Channel, string> = { in_app: "In-app", email: "Email", slack: "Slack" };

const keyOf = (choice: Choice) => `${choice.kind ?? "all"} ${choice.channel}`;

/**
 * What the user hears about, and where. Without SMTP there is no email, and without a
 * connection no Slack, and nothing about them here.
 */
export function NotificationsScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const query = useQuery(notificationSettingsQuery(workspace.slug));
  useAccessCheck(query.error);
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Notifications"
      description="Choose what you hear about, and where. These settings only apply to you."
      aside={
        <p className="flex gap-3 rounded-lg border border-border p-4 text-[13px] leading-[19px] text-muted-foreground">
          <Icon icon={BulbIcon} className="shrink-0 text-warning" />
          Subscribe to a single work item on its page to get updates without changing these defaults.
        </p>
      }
    >
      {query.data ? (
        <Settings slug={workspace.slug} settings={query.data} />
      ) : query.error ? (
        <Alert
          title="Couldn't load your settings"
          action={
            <Button variant="outline" size="small" icon={ReloadIcon} onClick={() => void query.refetch()}>
              Try again
            </Button>
          }
        >
          {query.error.message}
        </Alert>
      ) : (
        <output aria-label="Loading" className="flex py-6 text-muted-foreground">
          <Spinner size={20} />
        </output>
      )}
    </SettingsPage>
  );
}

function Settings({ slug, settings: { email, slack, kinds: chosen } }: { slug: string; settings: NotificationSettings }) {
  const { valueOf, choose } = useChoices(slug);
  const isOn: Record<Channel, boolean> = {
    in_app: true,
    email: email !== undefined && valueOf({ channel: "email", on: email.enabled }),
    slack: slack !== undefined && valueOf({ channel: "slack", on: slack.enabled }),
  };
  const shown: Channel[] = ["in_app", ...(email ? ["email" as const] : []), ...(slack ? ["slack" as const] : [])];
  const column = "flex w-14 shrink-0 justify-center sm:w-21";
  return (
    <>
      {shown.length > 1 && (
        <Card title="Delivery channels" description="Where notifications are sent.">
          <div className="px-4 pt-2.5 pb-4.5 sm:px-6">
            {email && (
              <Delivery icon={Mail01Icon} title="Email" description={email.address} label="Send emails" isOn={isOn.email} onChange={(on) => choose({ channel: "email", on })} />
            )}
            {slack && (
              <Delivery
                icon={SlackIcon}
                title="Slack"
                description={slack.paused ? "Paused until an admin connects Slack again" : `Direct messages in ${slack.account}`}
                label="Send direct messages in Slack"
                isOn={isOn.slack}
                onChange={(on) => choose({ channel: "slack", on })}
              />
            )}
          </div>
        </Card>
      )}
      <Card title="Notify me about" description={`${shown.length > 1 ? "Pick a channel for each event." : "Pick the events that show in your inbox."} Mentions always show in your inbox.`}>
        <div className="px-4 pt-2.5 pb-4.5 sm:px-6">
          <div aria-hidden className="flex h-10 items-center border-b border-border text-[12px] font-medium text-muted-foreground">
            <span className="flex-1">Event</span>
            {shown.map((channel) => (
              <span key={channel} className={column}>
                {channels[channel]}
              </span>
            ))}
          </div>
          {chosen.map((its) => {
            const { kind } = its;
            // An older page may not know what a newer server sends.
            if (!Object.hasOwn(kinds, kind)) return null;
            const { title, description } = kinds[kind];
            return (
              <fieldset key={kind} aria-label={title} className="flex min-h-14 items-center border-b border-border py-2">
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="text-[14px] leading-[17px] font-medium">{title}</span>
                  <span className="text-[12px] leading-[15px] text-muted-foreground">{description}</span>
                </span>
                {shown.map((channel) => (
                  <span key={channel} className={column}>
                    <Checkbox
                      label={`${title}: ${channels[channel]}`}
                      hideLabel
                      checked={valueOf({ kind, channel, on: its[channel] ?? false })}
                      // With a channel off as a whole, the choices stay visible for when it is back.
                      disabled={channel === "in_app" ? kind === "mention" : !isOn[channel]}
                      onChange={(event) => choose({ kind, channel, on: event.target.checked })}
                    />
                  </span>
                ))}
              </fieldset>
            );
          })}
        </div>
      </Card>
    </>
  );
}

type DeliveryProps = { icon: IconSvgElement; title: string; description: string; label: string; isOn: boolean; onChange: (on: boolean) => void };

const Delivery = ({ icon, title, description, label, isOn, onChange }: DeliveryProps) => (
  <div className="flex items-center gap-3.5 border-b border-border py-3.5">
    <span aria-hidden className="flex size-9 shrink-0 items-center justify-center rounded-[9px] bg-info-muted text-info">
      <Icon icon={icon} size={18} />
    </span>
    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
      <span className="text-[14px] font-medium">{title}</span>
      <span className="text-[13px] break-words text-muted-foreground">{description}</span>
    </span>
    <Switch label={label} hideLabel checked={isOn} onChange={(event) => onChange(event.target.checked)} />
  </div>
);

/** Saves each choice at once. The page shows it from the first moment, and what applies if that fails. */
function useChoices(slug: string) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [picked, setPicked] = useState<Record<string, Choice>>({}); // until they are saved
  const query = notificationSettingsQuery(slug);
  const scope = `notification-settings-${slug}`;
  const save = useMutation({
    scope: { id: scope },
    mutationKey: [scope],
    mutationFn: async ({ on, ...what }: Choice) => {
      const body = what.kind ? { kinds: [{ kind: what.kind, [what.channel]: on }] } : { [`${what.channel}_enabled`]: on };
      return (await api.PATCH("/api/v1/workspaces/{slug}/notification-settings", { params: { path: { slug } }, body })).data!;
    },
    onSuccess: async (saved) => {
      // What is being loaded may be from before this change.
      await queryClient.cancelQueries(query);
      queryClient.setQueryData(query.queryKey, saved);
    },
    onError: (error) => toast({ failed: true, topic: "notification-settings", title: "Couldn't save your choice", description: error.message }),
    onSettled: (_saved, _error, choice) => {
      setPicked((all) => (all[keyOf(choice)] === choice ? Object.fromEntries(Object.entries(all).filter(([key]) => key !== keyOf(choice))) : all));
      // The last one, for what another tab changed meanwhile.
      if (queryClient.isMutating({ mutationKey: [scope] }) === 1) void loadAgain(queryClient, query.queryKey);
    },
  });
  return {
    /** What the page shows for a choice, given what is stored. */
    valueOf: (stored: Choice) => (picked[keyOf(stored)] ?? stored).on,
    choose: (choice: Choice) => {
      setPicked((all) => ({ ...all, [keyOf(choice)]: choice }));
      save.mutate(choice);
    },
  };
}
