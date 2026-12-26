import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, type User, type Workspace } from "../../api/client";
import { fileBody } from "../../api/files";
import { Avatar } from "../../components/avatar";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { SelectField, TextField } from "../../components/field";
import { PictureControls, pictureHint, PictureProblem } from "../../components/picture-controls";
import { TimezoneOptions } from "../../components/timezone-select";
import { useDemo } from "../../demo";
import { required, useFieldErrors } from "../../form";
import { cityOf } from "../../timezone";
import { Card, SettingsPage } from "./settings-page";

const valuesOf = ({ name, title, timezone }: User) => ({ name, title, timezone });

export function ProfileScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const demo = useDemo();
  const [loaded, setLoaded] = useState(valuesOf(user));
  const [values, setValues] = useState(loaded);
  const [typing, setTyping] = useState(false); // since the last time it was saved
  const save = useMutation({
    mutationFn: async () => {
      const wanted = { ...values, name: values.name.trim(), title: values.title.trim() };
      // Only what the user changed: the rest may be newer on the server.
      const changed = Object.entries(wanted).filter(([name, value]) => value !== loaded[name as keyof typeof loaded]);
      return (await api.PATCH("/api/v1/me", { body: Object.fromEntries(changed) as Partial<typeof wanted> })).data!;
    },
    onSuccess: async (saved) => {
      setLoaded(valuesOf(saved));
      setValues(valuesOf(saved));
      setTyping(false);
      await Promise.all([router.invalidate(), queryClient.invalidateQueries({ queryKey: ["workspaces", "members"] })]);
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(save.error);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required(values, { name: "Enter your name." }))) save.mutate();
  };
  const field = (name: keyof typeof values) => ({
    name,
    value: values[name],
    error: errors[name],
    onChange: (event: { target: { value: string } }) => {
      setValues({ ...values, [name]: event.target.value });
      setTyping(true);
      clear(name);
    },
  });
  const cancel = () => {
    setLoaded(valuesOf(user));
    setValues(valuesOf(user));
    setTyping(false);
    save.reset();
    for (const name of Object.keys(values)) clear(name);
  };

  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Profile"
      description="How you appear to teammates across Pacetion."
      aside={<PublicProfile user={user} />}
    >
      {!demo && <PhotoCard user={user} slug={workspace.slug} />}
      <form noValidate onSubmit={submit} className="flex flex-col gap-6">
        <Card title="Personal details" description="Your name and email are visible to everyone in the workspace." divided>
          <div className="flex flex-col gap-4 p-5">
            {formError && <Alert title="Couldn't save your profile">{formError.message}</Alert>}
            <TextField label="Full name" autoComplete="name" maxLength={100} {...field("name")} />
            <div className="flex flex-col gap-4 sm:flex-row">
              <TextField label="Email" type="email" readOnly value={user.email} />
              <TextField label="Title" autoComplete="organization-title" maxLength={100} {...field("title")} />
            </div>
            <SelectField label="Timezone" {...field("timezone")}>
              <option value="">Not set</option>
              <TimezoneOptions value={values.timezone} />
            </SelectField>
          </div>
        </Card>
        <div className="flex items-center justify-end gap-2">
          <p aria-live="polite" className="mr-1 text-[13px] text-muted-foreground">
            {save.isSuccess && !typing && "Saved."}
          </p>
          <Button variant="outline" disabled={save.isPending} onClick={cancel}>
            Cancel
          </Button>
          <Button type="submit" loading={save.isPending}>
            Save changes
          </Button>
        </div>
      </form>
    </SettingsPage>
  );
}

/** The picture is saved as soon as it is chosen, apart from the texts below it. */
function PhotoCard({ user, slug }: { user: User; slug: string }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [refused, setRefused] = useState<string>();
  const save = useMutation({
    mutationFn: async (file: File | undefined) => (file ? api.PUT("/api/v1/me/picture", await fileBody(file)) : api.DELETE("/api/v1/me/picture")),
    onSuccess: () => Promise.all([router.invalidate(), queryClient.invalidateQueries({ queryKey: ["workspaces", "pictures", slug] })]),
  });
  const start = (file?: File) => {
    setRefused(undefined);
    save.mutate(file);
  };
  return (
    <Card title="Photo" divided>
      <div className="flex flex-col gap-4 p-5">
        <div className="flex items-center gap-4">
          <Avatar id={user.id} name={user.name} size={64} />
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <p className="text-[14px] font-semibold break-words">{user.name}</p>
            <p className="text-[13px] text-muted-foreground">{pictureHint}</p>
          </div>
          <PictureControls
            of="photo"
            hasPicture={user.picture_id !== undefined}
            pending={save.isPending ? (save.variables ? "upload" : "remove") : undefined}
            onUpload={start}
            onRemove={start}
            onRefuse={setRefused}
          />
        </div>
        <PictureProblem message={refused ?? save.error?.message} />
      </div>
    </Card>
  );
}

function PublicProfile({ user }: { user: User }) {
  const about = [user.title, user.timezone && cityOf(user.timezone)].filter(Boolean).join(" · ");
  return (
    <section aria-label="Public profile" className="hidden flex-col gap-2.5 rounded-lg border border-border bg-background p-4 xl:flex">
      <h2 className="text-[12px] font-semibold text-muted-foreground">Public profile</h2>
      <div className="flex items-center gap-2.5">
        <Avatar id={user.id} name={user.name} size={40} />
        <div className="flex min-w-0 flex-col gap-0.5">
          <p className="text-[14px] font-semibold break-words">{user.name}</p>
          {about && <p className="text-[12px] break-words text-muted-foreground">{about}</p>}
        </div>
      </div>
    </section>
  );
}
