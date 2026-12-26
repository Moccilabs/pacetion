import { type FormEvent, useState } from "react";
import type { User, Workspace } from "../../api/client";
import { TimezoneOptions } from "../../components/timezone-select";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { WorkspaceLogo } from "../../components/brand";
import { TextAreaField, TextField } from "../../components/field";
import { PictureControls, pictureHint, PictureProblem } from "../../components/picture-controls";
import { Select } from "../../components/select";
import { required, useFieldErrors } from "../../form";
import { can } from "../../roles";
import { slugProblems, useSlugAvailability } from "../../slug-availability";
import { ConflictNotice } from "./conflict-notice";
import { DangerZone } from "./danger-zone";
import { MembersCard } from "./members-card";
import { OnThisPage, type PageSection } from "./on-this-page";
import { Card, CardFooter, SettingRow, SettingsPage } from "./settings-page";
import { codeOf, useWorkspaceSettings } from "./use-workspace-settings";

const weekStarts: Record<Workspace["week_start"], string> = { monday: "Monday", sunday: "Sunday", saturday: "Saturday" };

export function GeneralScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const owner = can(workspace, "workspace.delete");
  const settings = useWorkspaceSettings(workspace);
  const sections: PageSection[] = [
    { id: "workspace-profile", title: "Workspace profile" },
    { id: "preferences", title: "Preferences" },
    { id: "members", title: "Members" },
  ];
  if (owner) sections.push({ id: "danger-zone", title: "Danger zone", danger: true });

  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="General"
      description="Manage your workspace name, preferences and members."
      aside={<OnThisPage sections={sections} />}
    >
      {settings.conflict && (
        <ConflictNotice title="Someone else changed these settings" loading={settings.loadLatest.isPending} onLoad={() => settings.loadLatest.mutate()}>
          {settings.loadLatest.error
            ? settings.loadLatest.error.message
            : `Everyone in ${settings.saved.name} already sees the newer version. Your changes are still here, but not saved. Loading the latest version replaces them.`}
        </ConflictNotice>
      )}
      <ProfileCard settings={settings} />
      <PreferencesCard settings={settings} />
      <MembersCard user={user} workspace={workspace} onDenied={settings.recheckAccess} />
      {owner && <DangerZone user={user} workspace={workspace} onDenied={settings.recheckAccess} />}
    </SettingsPage>
  );
}

type Settings = ReturnType<typeof useWorkspaceSettings>;

/** The logo is saved as soon as it is chosen, apart from the texts below it. */
function LogoRow({ settings: { saved, logo, conflict } }: { settings: Settings }) {
  const [refused, setRefused] = useState<string>();
  const start = (file?: File) => {
    setRefused(undefined);
    logo.mutate(file);
  };
  return (
    <div className="flex flex-col gap-2">
      <div className="flex gap-4 max-sm:flex-col max-sm:gap-3 sm:items-center">
        <WorkspaceLogo workspace={saved} size={64} radius={14} />
        <div className="flex min-w-0 flex-1 flex-col gap-[3px]">
          <h3 className="text-[14px] font-medium">Workspace logo</h3>
          <p className="text-[13px] text-muted-foreground">{pictureHint}</p>
        </div>
        <PictureControls
          of="logo"
          small
          hasPicture={saved.logo_id !== undefined}
          pending={logo.isPending ? (logo.variables ? "upload" : "remove") : undefined}
          onUpload={start}
          onRemove={start}
          onRefuse={setRefused}
        />
      </div>
      <PictureProblem message={refused ?? (conflict ? undefined : logo.error?.message)} />
    </div>
  );
}

function ProfileCard({ settings }: { settings: Settings }) {
  const { saved, draft, edit, profile, conflict } = settings;
  const [typing, setTyping] = useState(false); // since the last time it was saved
  const slugChanged = draft.slug !== saved.slug;
  const availability = useSlugAvailability(slugChanged ? draft.slug : "");
  const taken = codeOf(profile.error) === "slug_taken";
  const { errors, formError, check, clear } = useFieldErrors(conflict ? null : profile.error, taken ? { slug: slugProblems.taken } : undefined);
  const address = `${window.location.host}/`;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const found = required(draft, { name: "Enter a name.", slug: "Enter a URL." });
    if (slugChanged && draft.slug && availability?.reason) found.slug = slugProblems[availability.reason];
    if (!check(event, found)) return;
    setTyping(false);
    profile.mutate({ name: draft.name.trim(), slug: draft.slug, description: draft.description.trim() });
  };
  const field = (name: "name" | "slug" | "description") => ({
    name,
    value: draft[name],
    onChange: (event: { target: { value: string } }) => {
      edit({ [name]: name === "slug" ? event.target.value.toLowerCase() : event.target.value });
      setTyping(true);
      clear(name);
    },
  });

  return (
    <Card id="workspace-profile" title="Workspace profile" description="How your workspace appears to members and in invites.">
      <form noValidate onSubmit={submit}>
        <div className="flex flex-col gap-[18px] px-4 pt-4 pb-5 sm:px-6">
          {formError && <Alert title="Couldn't save the changes">{formError.message}</Alert>}
          <LogoRow settings={settings} />
          <div className="flex flex-col gap-[18px] sm:flex-row sm:gap-4">
            <TextField
              label="Workspace name"
              autoComplete="organization"
              maxLength={80}
              error={errors.name}
              help="This is your workspace's visible name."
              {...field("name")}
            />
            <TextField
              label="Workspace URL"
              prefix={address}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={48}
              error={errors.slug ?? (slugChanged && availability?.reason ? slugProblems[availability.reason] : undefined)}
              help={slugChanged && availability?.available ? `✓ ${address}${draft.slug} is available. The old address stops working.` : "Changing this breaks existing links."}
              helpTone={slugChanged && availability?.available ? "success" : "muted"}
              {...field("slug")}
            />
          </div>
          <TextAreaField
            label="Description"
            maxLength={160}
            error={errors.description}
            help="Shown on the invite page. Max 160 characters."
            {...field("description")}
          />
        </div>
        <CardFooter>
          <p aria-live="polite" className="text-muted-foreground">
            {profile.isSuccess && !typing ? "Saved. Everyone in the workspace sees the changes." : "Changes are visible to everyone in the workspace."}
          </p>
          <Button type="submit" size="small" loading={profile.isPending}>
            Save changes
          </Button>
        </CardFooter>
      </form>
    </Card>
  );
}

/** These are saved as soon as they are chosen. */
function PreferencesCard({ settings: { draft, choose, preferences, conflict } }: { settings: Settings }) {
  return (
    <Card id="preferences" title="Preferences" description="Defaults that apply to everyone in this workspace.">
      <div className="px-4 pb-1 sm:px-6">
        {preferences.isError && !conflict && (
          <div className="pt-4">
            <Alert title="Couldn't save the change">{preferences.error.message}</Alert>
          </div>
        )}
        <SettingRow title="Default timezone" description="Used for due dates and cycle boundaries.">
          <Select
            aria-label="Default timezone"
            className="w-[220px]"
            value={draft.timezone}
            onChange={(event) => choose({ timezone: event.target.value })}
          >
            <TimezoneOptions value={draft.timezone} />
          </Select>
        </SettingRow>
        <SettingRow title="Week starts on" description="Affects calendars and cycle planning.">
          <Select
            aria-label="Week starts on"
            className="w-[160px]"
            value={draft.week_start}
            onChange={(event) => choose({ week_start: event.target.value as Workspace["week_start"] })}
          >
            {Object.entries(weekStarts).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </Select>
        </SettingRow>
      </div>
    </Card>
  );
}
