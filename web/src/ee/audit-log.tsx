import { Calendar03Icon, SecurityCheckIcon, Tick02Icon, UserIcon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch as useAddress } from "@tanstack/react-router";
import { Fragment, type ReactNode } from "react";
import type { User, Workspace } from "../api/client";
import { useCloud } from "../cloud";
import { Button, buttonClass, Spinner } from "../components/button";
import { Alert } from "../components/feedback";
import { Checkbox } from "../components/field";
import { Icon, type IconSvgElement } from "../components/icon";
import { Popover } from "../components/popover";
import { useSearch } from "../components/search-field";
import { can } from "../roles";
import { useAccessCheck } from "../screens/members/table-parts";
import { SettingsPage } from "../screens/settings/settings-page";
import { choiceClass } from "../screens/work-items/pickers";
import { dayOf, fullDate, plainDate, today } from "../screens/work-items/view";
import {
  type AuditFilter,
  auditLogQuery,
  auditPeopleQuery,
  chosenPeopleQuery,
  everything,
  exportURL,
  filterOf,
  isFiltered,
  maxPeople,
  type Period,
  periods,
  searchOf,
} from "./audit-log-queries";
import { type AuditEntry, detailsOf, type Group, groupNames, system, titleOf } from "./audit-log-text";
import { lastDay } from "./queries";

type PageProps = { user: User; workspace: Workspace };

export function AuditLogScreen({ user, workspace }: PageProps) {
  const filter = filterOf(useAddress({ strict: false }));
  const navigate = useNavigate();
  const setFilter: FilterProps["onChange"] = (change) =>
    void navigate({
      to: "/$slug/settings/$page",
      params: { slug: workspace.slug, page: "audit-log" },
      // Whoever is faster than the page changes what they have just chosen, not what it still shows.
      search: ((search: Record<string, unknown>) => {
        const current = filterOf(search);
        return searchOf({ ...current, ...change(current) });
      }) as never,
      replace: true,
    });
  const query = useInfiniteQuery(auditLogQuery(workspace.slug, filter));
  useAccessCheck(query.error);
  const first = query.data?.pages[0];
  const entries = query.data?.pages.flatMap((page) => page?.items ?? []) ?? [];
  const timezone = user.timezone;
  const cloud = useCloud();

  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Audit log"
      description="Who changed access, settings and security, and when."
      aside={first && <KeptFor since={fullDate(dayOf(first.recording_since, timezone))} />}
    >
      {first === null && (cloud ? <NotInPlan workspace={workspace} /> : <NeedsLicense user={user} slug={workspace.slug} />)}
      {first === undefined && (query.error ? <Alert title="Couldn't load the audit log">{query.error.message}</Alert> : <Loading />)}
      {first && (
        <>
          {first.license.state === "ended" && (cloud ? <PlanChanged /> : <LicenseEnded at={first.license.ended_at} />)}
          {first.empty ? (
            <Message title="Nothing recorded yet">Changes to access, settings and security appear here from now on.</Message>
          ) : (
            // On a phone the export comes last, and gets the focus where it is on wide screens.
            <div className="@container grid grid-cols-[minmax(0,1fr)] items-start gap-6 sm:grid-cols-[minmax(0,1fr)_auto]">
              <Filters slug={workspace.slug} filter={filter} onChange={setFilter} />
              <a href={exportURL(workspace.slug, filter)} download className={`order-last justify-self-start sm:order-none ${buttonClass({ variant: "outline", size: "small" })}`}>
                Export CSV
              </a>
              <div aria-busy={query.isPlaceholderData} className={`flex flex-col items-start gap-6 transition-opacity duration-150 sm:col-span-2 ${query.isPlaceholderData ? "opacity-50" : ""}`}>
                {entries.length > 0 ? (
                  <Entries entries={entries} timezone={timezone} />
                ) : (
                  <Message
                    title="No entries match these filters"
                    action={
                      isFiltered(filter) && (
                        <Button variant="outline" size="small" onClick={() => setFilter(() => everything)}>
                          Clear filters
                        </Button>
                      )
                    }
                  >
                    Try another person, event or time.
                  </Message>
                )}
                {query.isFetchNextPageError && <Alert title="Couldn't load older entries">{query.error?.message}</Alert>}
                {query.hasNextPage && (
                  <Button variant="outline" size="small" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
                    Load older entries
                  </Button>
                )}
              </div>
            </div>
          )}
        </>
      )}
    </SettingsPage>
  );
}

function KeptFor({ since }: { since: string }) {
  const row = "flex items-center justify-between gap-3";
  return (
    <section aria-label="Kept for" className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4 text-[13px] leading-[18px]">
      <h2 className="font-semibold">Kept for</h2>
      <p className={row}>
        All entries <span className="font-semibold">No limit</span>
      </p>
      <p className={row}>
        Recording since <span className="font-semibold">{since}</span>
      </p>
    </section>
  );
}

function NeedsLicense({ user, slug }: { user: User; slug: string }) {
  const title = "The audit log needs a license";
  return (
    <section aria-label={title} className="overflow-hidden rounded-lg border border-border bg-card">
      <h2 className="border-b border-border px-[18px] py-3 text-[14px] leading-5 font-semibold">{title}</h2>
      <div className="flex flex-col gap-4 p-[18px] text-[14px] leading-5">
        <p>
          The audit log shows who changed access, settings and security, and when. It is part of the paid features for this installation, and it starts to record
          with the first license.
        </p>
        {user.is_instance_admin ? (
          <Link to="/$slug/settings/$page" params={{ slug, page: "license" }} className={`self-start ${buttonClass({ size: "small" })}`}>
            Go to License
          </Link>
        ) : (
          <p>The person who manages this installation can add one.</p>
        )}
      </div>
    </section>
  );
}

/** The same in the cloud, where the workspace has a plan instead. */
function NotInPlan({ workspace }: { workspace: Workspace }) {
  const title = "The audit log isn't in your plan";
  return (
    <section aria-label={title} className="overflow-hidden rounded-lg border border-border bg-card">
      <h2 className="border-b border-border px-[18px] py-3 text-[14px] leading-5 font-semibold">{title}</h2>
      <div className="flex flex-col gap-4 p-[18px] text-[14px] leading-5">
        <p>The audit log shows who changed access, settings and security, and when. Changes are being recorded, and you can read them with a plan that has the audit log.</p>
        {can(workspace, "billing.manage") ? (
          <Link to="/$slug/settings/$page" params={{ slug: workspace.slug, page: "billing" }} className={`self-start ${buttonClass({ size: "small" })}`}>
            See plans
          </Link>
        ) : (
          <p>An owner of the workspace can choose another plan.</p>
        )}
      </div>
    </section>
  );
}

function PlanChanged() {
  return (
    <section aria-label="Plan" className="flex flex-col gap-2 rounded-lg border border-border bg-warning-muted p-3.5 text-[12px]">
      <h2 className="text-[13px] font-semibold text-warning">Your plan no longer includes the audit log</h2>
      <p>Pacetion still records changes, and you can still read and export them.</p>
    </section>
  );
}

function LicenseEnded({ at }: { at: string | undefined }) {
  return (
    <section aria-label="License" className="flex flex-col gap-2 rounded-lg border border-border bg-warning-muted p-3.5 text-[12px]">
      {/* The key may also have been replaced by one without the audit log. */}
      <h2 className="text-[13px] font-semibold text-warning">{at ? `Your license ended on ${lastDay(at)}` : "Your license doesn't include the audit log"}</h2>
      <p>Pacetion still records changes, and you can still read and export them.</p>
    </section>
  );
}

const frame = "w-full rounded-lg border border-border bg-background";

function Message({ title, action, children }: { title: string; action?: ReactNode; children: string }) {
  return (
    <section aria-label={title} className={`flex flex-col items-center gap-1.5 px-6 py-14 text-center ${frame}`}>
      <h2 className="text-[14px] leading-5 font-semibold">{title}</h2>
      <p className="text-[13px] leading-[18px] text-muted-foreground">{children}</p>
      {action}
    </section>
  );
}

function Loading() {
  return (
    <output aria-label="Loading" className={`flex justify-center py-14 text-muted-foreground ${frame}`}>
      <Spinner size={20} />
    </output>
  );
}

/** "Today 08:12", "Yesterday 17:40", "22 Dec 11:03", and with the year when it is another one. */
export function moment(at: string, timezone: string, now = new Date()): string {
  const day = dayOf(at, timezone);
  const current = today(timezone, now);
  const before = new Date(Date.parse(`${current}T00:00:00Z`) - 86_400_000).toISOString().slice(0, 10);
  const name = day === current ? "Today" : day === before ? "Yesterday" : plainDate(day, current);
  return `${name} ${clock(at, timezone)}`;
}

function clock(at: string, timezone: string): string {
  const format = (timeZone?: string) => new Intl.DateTimeFormat("en-GB", { timeZone, hour: "2-digit", minute: "2-digit" }).format(new Date(at));
  try {
    return format(timezone || undefined);
  } catch {
    return format(); // the server knows more timezones than this browser
  }
}

/** The exact time, for whoever points at one. */
const exact = (at: string, timezone: string) => `${fullDate(dayOf(at, timezone))} ${clock(at, timezone)}`;

// One table for both: where there is no room for four columns, each row is a card.
const header = "text-left text-[12px] font-medium text-muted-foreground first:pl-4 last:pr-4";
const cell = "p-0 @2xl:table-cell @2xl:align-middle @2xl:py-3.5 @2xl:pr-4 @2xl:first:pl-4";

function Entries({ entries, timezone }: { entries: AuditEntry[]; timezone: string }) {
  return (
    <div className={`overflow-hidden ${frame}`}>
      <table aria-label="Entries" className="block w-full table-fixed border-collapse text-[13px] leading-[19px] @2xl:table">
        <thead className="sr-only @2xl:not-sr-only @2xl:table-header-group">
          <tr className="h-10 bg-sidebar">
            <th scope="col" className={`w-[162px] ${header}`}>
              When
            </th>
            <th scope="col" className={`w-[166px] ${header}`}>
              Person
            </th>
            <th scope="col" className={`w-[186px] ${header}`}>
              Event
            </th>
            <th scope="col" className={header}>
              Details
            </th>
          </tr>
        </thead>
        <tbody className="block @2xl:table-row-group">
          {entries.map((entry) => (
            <tr
              key={entry.id}
              className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-0.5 border-t border-border px-3.5 py-2.5 [grid-template-areas:'event_when''details_details''person_person'] first:border-t-0 @2xl:table-row @2xl:first:border-t"
            >
              <td className={`[grid-area:when] text-[12px] text-muted-foreground @2xl:text-[13px] @2xl:font-medium @2xl:text-foreground ${cell}`}>
                <time dateTime={entry.created_at} title={exact(entry.created_at, timezone)}>
                  {moment(entry.created_at, timezone)}
                </time>
              </td>
              <td className={`[grid-area:person] text-[12px] break-words text-muted-foreground @2xl:text-[13px] ${cell}`}>
                {entry.actor?.name ?? system}
              </td>
              <td className={`[grid-area:event] font-medium break-words @2xl:font-normal @2xl:text-muted-foreground ${cell}`}>
                {titleOf(entry.event)}
              </td>
              <td className={`[grid-area:details] break-words @2xl:text-muted-foreground ${cell}`}>
                {detailsOf(entry)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

type FilterProps = { slug: string; filter: AuditFilter; onChange: (change: (current: AuditFilter) => Partial<AuditFilter>) => void };

const toggled = <T,>(list: T[], one: T, on: boolean) => [...list.filter((other) => other !== one), ...(on ? [one] : [])];

function Filters({ slug, filter, onChange }: FilterProps) {
  const chosen = useQuery(chosenPeopleQuery(slug, filter.people)).data ?? [];
  const names = filter.people.map((ref) => chosen.find((person) => person.ref === ref)?.name ?? "…");
  return (
    <fieldset aria-label="Filters" className="flex min-w-0 flex-wrap items-center gap-2">
      <Chip name="Person" icon={UserIcon} chosen={names}>
        {() => <PersonFilter slug={slug} filter={filter} onChange={onChange} />}
      </Chip>
      <Chip name="Event" icon={SecurityCheckIcon} chosen={filter.groups.map((group) => groupNames[group])}>
        {() => (
          <ul>
            {(Object.keys(groupNames) as Group[]).map((group) => (
              <Option
                key={group}
                name={groupNames[group]}
                checked={filter.groups.includes(group)}
                onChange={(checked) => onChange(({ groups }) => ({ groups: toggled(groups, group, checked) }))}
              />
            ))}
          </ul>
        )}
      </Chip>
      <Chip name="Time" icon={Calendar03Icon} chosen={[]} usual={periods[filter.days]} isSet={filter.days !== everything.days}>
        {(close) => (
          <ul>
            {([7, 30, 90, 0] as Period[]).map((days) => (
              <li key={days}>
                <button
                  type="button"
                  aria-pressed={days === filter.days}
                  onClick={() => {
                    onChange(() => ({ days }));
                    close();
                  }}
                  className={`${choiceClass} focus-visible:outline-offset-[-2px] ${days === filter.days ? "bg-muted" : ""}`}
                >
                  <span className="flex-1 text-left">{periods[days]}</span>
                  {days === filter.days && <Icon icon={Tick02Icon} size={14} />}
                </button>
              </li>
            ))}
          </ul>
        )}
      </Chip>
      {isFiltered(filter) && (
        <Button variant="ghost" size="small" className="h-[30px]" onClick={() => onChange(() => everything)}>
          Clear
        </Button>
      )}
    </fieldset>
  );
}

type ChipProps = {
  name: string;
  icon: IconSvgElement;
  /** Stands on the button instead of the name: the first one, and how many more there are. */
  chosen: string[];
  /** For a filter that always has a value. */
  usual?: string;
  isSet?: boolean;
  children: (close: () => void) => ReactNode;
};

function Chip({ name, icon, chosen, usual, isSet = chosen.length > 0, children }: ChipProps) {
  return (
    <Popover
      label={`Filter by ${name.toLowerCase()}${usual || chosen.length > 0 ? `: ${usual ?? chosen.join(", ")}` : ""}`}
      triggerClassName={`flex h-[30px] max-w-full min-w-0 items-center gap-1.5 rounded-md border border-border px-2.5 text-[13px] font-medium shadow-control hover:bg-accent ${isSet ? "bg-muted" : "bg-background"}`}
      trigger={
        <>
          <Icon icon={icon} size={14} className="text-muted-foreground" />
          <span className="truncate">{usual ?? chosen[0] ?? name}</span>
          {chosen.length > 1 && <span className="text-muted-foreground">+{chosen.length - 1}</span>}
        </>
      }
    >
      {children}
    </Popover>
  );
}

function Option({ name, checked, onChange }: { name: string; checked: boolean; onChange: (checked: boolean) => void }) {
  return (
    <li className={choiceClass}>
      <Checkbox className="flex-1 self-stretch" label={<span className="block truncate text-[14px]">{name}</span>} checked={checked} onChange={(event) => onChange(event.target.checked)} />
    </li>
  );
}

function PersonFilter({ slug, filter, onChange }: FilterProps) {
  const { search, ...field } = useSearch();
  const { data: found, error, isPlaceholderData } = useQuery(auditPeopleQuery(slug, search));
  const chosen = useQuery(chosenPeopleQuery(slug, filter.people)).data ?? [];
  if (error) return <Alert title="Couldn't load the people">{error.message}</Alert>;
  // Whoever is chosen can be taken away again, also when there are too many people to list all.
  const others = search ? [] : chosen.filter(({ ref }) => filter.people.includes(ref) && !found?.some((person) => person.ref === ref));
  const people = [...others, ...(found ?? [])];
  return (
    <Fragment>
      <input
        type="search"
        aria-label="Search people"
        placeholder="Search people"
        maxLength={200}
        value={field.typed}
        onChange={(event) => field.setTyped(event.target.value)}
        className="control mb-1.5 h-9 w-full px-3 text-[14px] outline-none placeholder:text-muted-foreground"
      />
      <ul aria-label="People" aria-busy={isPlaceholderData || !found}>
        {people.map(({ ref, name }) => (
          <Option
            key={ref}
            name={name}
            checked={filter.people.includes(ref)}
            onChange={(checked) => onChange((current) => ({ people: toggled(current.people, ref, checked) }))}
          />
        ))}
      </ul>
      {(people.length === 0 || found?.length === maxPeople) && (
        <p className="px-2 py-1.5 text-[13px] text-muted-foreground">{!found ? "Loading…" : people.length === 0 ? "Nobody in the log has this name." : "Search to find more people."}</p>
      )}
    </Fragment>
  );
}
