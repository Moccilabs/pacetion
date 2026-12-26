import { UserAdd01Icon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import type { Invite, User, Workspace } from "../../api/client";
import { membersQuery, useSendsEmail } from "../../api/queries";
import { Avatar } from "../../components/avatar";
import { Badge } from "../../components/badge";
import { Button, buttonClass } from "../../components/button";
import { Alert } from "../../components/feedback";
import { TextField } from "../../components/field";
import { Select } from "../../components/select";
import { closedAccount } from "../../cloud";
import { useInviteForm } from "../../invite-form";
import { type Role, roles } from "../../roles";
import { count } from "../../time";
import { InviteLinksModal } from "../members/invite-modal";
import { MemberMenu, MemberRole, useMemberActions } from "../members/member-table";
import { useAccessCheck } from "../members/table-parts";
import { Card, CardFooter } from "./settings-page";

const shown = 5;

/** The first members, and a quick way to invite one more. The members page has the rest. */
export function MembersCard({ user, workspace, onDenied }: { user: User; workspace: Workspace; onDenied: () => Promise<void> }) {
  const query = useInfiniteQuery(membersQuery(workspace.slug, { search: "", role: "" }));
  useAccessCheck(query.error, onDenied);
  const actions = useMemberActions(user, workspace, { onDenied });
  const [created, setCreated] = useState<{ round: number; invites: Invite[] }>({ round: 0, invites: [] });
  const sendsEmail = useSendsEmail();
  const first = query.data?.pages[0];

  return (
    <Card id="members" title="Members" description="Invite teammates and manage what they can do.">
      <div className="flex flex-col gap-[18px] px-4 pt-4 pb-5 sm:px-6">
        <InviteByEmail
          key={created.round}
          workspace={workspace}
          help={sendsEmail && created.invites[0] && `Invite sent to ${created.invites[0].email}.`}
          onCreated={(invites) => setCreated({ round: created.round + 1, invites })}
        />
        {query.isError && <Alert title="Couldn't load the members">{query.error.message}</Alert>}
        {actions.failures}
        {first && (
          <ul className="divide-y divide-border overflow-hidden rounded-md border border-border">
            {first.items.slice(0, shown).map((member) => {
              const person = { workspace, member, isUser: member.user_id === user.id, actions };
              return (
                <li key={member.user_id} className="flex min-h-14 items-center gap-3 px-3.5 py-2">
                  <Avatar id={member.user_id} name={member.name} size={32} />
                  <div className="flex min-w-0 flex-1 flex-col gap-px">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-[14px] font-medium">{member.name}</span>
                      {person.isUser && <Badge>You</Badge>}
                    </span>
                    <span className="truncate text-[12px] text-muted-foreground">{member.email || closedAccount}</span>
                  </div>
                  <div className="flex shrink-0 items-center gap-1 text-[13px]">
                    <MemberRole {...person} className="w-[104px] sm:w-[130px]" />
                    <div className="flex w-8 justify-center">
                      <MemberMenu {...person} />
                    </div>
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </div>
      <CardFooter>
        <p className="text-muted-foreground">{first && `${count(first.total, "member")} in this workspace.`}</p>
        <Link to="/$slug/settings/members" params={{ slug: workspace.slug }} className={buttonClass({ variant: "outline", size: "small" })}>
          Manage members
        </Link>
      </CardFooter>
      {actions.dialogs}
      {!sendsEmail && created.invites.length > 0 && (
        <InviteLinksModal invites={created.invites} onClose={() => setCreated({ ...created, invites: [] })} />
      )}
    </Card>
  );
}

type InviteByEmailProps = { workspace: Workspace; help: string | false | undefined; onCreated: (invites: Invite[]) => void };

function InviteByEmail({ workspace, help, onCreated }: InviteByEmailProps) {
  const form = useInviteForm(workspace, onCreated, 1);
  const person = form.people[0]!;
  return (
    <form noValidate onSubmit={form.submit} className="flex flex-col gap-3">
      {form.formError && <Alert title="Nobody was invited">{form.formError.message}</Alert>}
      <div className="flex flex-wrap items-start gap-2 sm:flex-nowrap">
        <TextField
          label="Invite by email"
          name={`email-${person.id}`}
          type="email"
          autoComplete="off"
          placeholder="name@company.com"
          maxLength={254}
          value={person.email}
          error={form.errors[person.id]}
          help={help}
          helpTone="success"
          onChange={(event) => form.change(person.id, { email: event.target.value })}
        />
        <Select
          aria-label="Role of the new member"
          className="flex-1 sm:mt-6 sm:w-[130px] sm:flex-none"
          value={person.role}
          onChange={(event) => form.change(person.id, { role: event.target.value as Role })}
        >
          {form.roles.map((role) => (
            <option key={role} value={role}>
              {roles[role].name}
            </option>
          ))}
        </Select>
        <Button type="submit" icon={UserAdd01Icon} disabled={form.filled === 0} loading={form.isPending} className="sm:mt-6">
          Invite
        </Button>
      </div>
    </form>
  );
}
