import { PlusSignIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { api, ApiError, type Invite, type Workspace } from "./api/client";
import { useSendsEmail } from "./api/queries";
import { LinkField } from "./components/copy";
import { Alert } from "./components/feedback";
import { TextField } from "./components/field";
import { Icon } from "./components/icon";
import { Select } from "./components/select";
import { manageableRoles, type Role, roles } from "./roles";

const maxRows = 20;

type Person = { id: number; email: string; role: Role };

const emptyRow = (id: number): Person => ({ id, email: "", role: "member" });

/** The state of a form that invites people. Rows without an address are left out. */
export function useInviteForm(workspace: Workspace, onCreated: (invites: Invite[]) => void, rows = 3) {
  const queryClient = useQueryClient();
  const [people, setPeople] = useState(() => Array.from({ length: rows }, (_, id) => emptyRow(id)));
  const [errors, setErrors] = useState<Record<number, string | undefined>>({});
  const filled = people.filter((person) => person.email.trim());

  const create = useMutation({
    mutationFn: async (sent: Person[]) => {
      const body = { invites: sent.map(({ email, role }) => ({ email: email.trim(), role })) };
      return (await api.POST("/api/v1/workspaces/{slug}/invites", { params: { path: { slug: workspace.slug } }, body })).data!.items;
    },
    onSuccess: async (invites) => {
      await queryClient.invalidateQueries({ queryKey: ["workspaces", "invites", workspace.slug] });
      onCreated(invites);
    },
    onError: (error, sent) => {
      // The server counts the rows it got; the empty ones in between were not sent.
      if (error instanceof ApiError) setErrors(Object.fromEntries(sent.map((person, n) => [person.id, sentence(error.fields[`invites[${n}].email`])])));
    },
  });
  const atRows = Object.values(errors).some(Boolean);

  return {
    people,
    errors,
    roles: manageableRoles(workspace),
    filled: filled.length,
    isPending: create.isPending,
    /** An error that belongs to no row. */
    formError: atRows ? null : create.error,
    change(id: number, change: Partial<Person>) {
      setPeople((current) => current.map((person) => (person.id === id ? { ...person, ...change } : person)));
      if (change.email !== undefined) setErrors((current) => ({ ...current, [id]: undefined }));
    },
    add: () => setPeople((current) => [...current, emptyRow(current.length)]),
    submit(event: FormEvent<HTMLFormElement>) {
      event.preventDefault();
      const bad = filled.filter((person) => !/^[^\s@]+@[^\s@]+$/.test(person.email.trim()));
      setErrors(Object.fromEntries(bad.map((person) => [person.id, "Enter a valid email address."])));
      const input = bad[0] && event.currentTarget.elements.namedItem(`email-${bad[0].id}`);
      if (input instanceof HTMLElement) input.focus();
      if (filled.length > 0 && bad.length === 0) create.mutate(filled);
    },
  };
}

const sentence = (text: string | undefined) => text && `${text[0]!.toUpperCase()}${text.slice(1)}.`;

type InviteForm = ReturnType<typeof useInviteForm>;

/** The label of the button. It only promises an email when one will be sent. */
export function useInviteLabel({ filled }: Pick<InviteForm, "filled">) {
  const sendsEmail = useSendsEmail();
  if (filled === 0) return sendsEmail ? "Send invites" : "Create invite links";
  if (sendsEmail) return filled === 1 ? "Send 1 invite" : `Send ${filled} invites`;
  return filled === 1 ? "Create 1 invite link" : `Create ${filled} invite links`;
}

export function InviteRows({ form }: { form: InviteForm }) {
  return (
    <div className="flex flex-col gap-2.5">
      {form.formError && <Alert title="Nobody was invited">{form.formError.message}</Alert>}
      {form.people.map((person, n) => (
        <div key={person.id} className="flex items-start gap-2">
          <TextField
            label={`Email address ${n + 1}`}
            hideLabel
            name={`email-${person.id}`}
            type="email"
            autoComplete="off"
            placeholder="name@company.com"
            maxLength={254}
            value={person.email}
            error={form.errors[person.id]}
            onChange={(event) => form.change(person.id, { email: event.target.value })}
          />
          <Select
            aria-label={`Role ${n + 1}`}
            className="w-[124px] shrink-0"
            value={person.role}
            onChange={(event) => form.change(person.id, { role: event.target.value as Role })}
          >
            {form.roles.map((role) => (
              <option key={role} value={role}>
                {roles[role].name}
              </option>
            ))}
          </Select>
        </div>
      ))}
      {form.people.length < maxRows && (
        <button type="button" onClick={form.add} className="flex h-[30px] items-center gap-2 self-start rounded-md px-1 text-[13px] font-medium hover:bg-accent">
          <Icon icon={PlusSignIcon} size={14} />
          Add another
        </button>
      )}
    </div>
  );
}

/** What to do with new invites on an installation that sends no email. */
export const passLinksOn = "Email isn't set up on this server. Copy each link and pass it on yourself. A link works once, for 7 days.";

export function InviteLinks({ invites }: { invites: Invite[] }) {
  return (
    <ul className="flex flex-col gap-4">
      {invites.map((invite) => (
        <li key={invite.id} className="flex flex-col gap-2">
          <p className="flex justify-between gap-2 text-[13px]">
            <span className="min-w-0 font-medium break-words">{invite.email}</span>
            <span className="text-muted-foreground">{roles[invite.role].name}</span>
          </p>
          <LinkField label={`Invite link for ${invite.email}`} url={invite.url ?? ""} subject={invite.email} />
        </li>
      ))}
    </ul>
  );
}
