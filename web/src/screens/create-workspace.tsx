import { CubeIcon, Image01Icon, SourceCodeIcon, SparklesIcon } from "@hugeicons/core-free-icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useEffect, useState } from "react";
import { api, ApiError, type SlugAvailability, type User } from "../api/client";
import { slugAvailabilityQuery } from "../api/queries";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { SelectField, TextField } from "../components/field";
import { Icon } from "../components/icon";
import { required, useFieldErrors } from "../form";
import { slugFromName } from "../slug";
import { OnboardingBody, OnboardingFooter, OnboardingHeading, OnboardingLayout } from "./onboarding-layout";

const teamSizes = [
  ["1-5", "1 – 5 people"],
  ["6-20", "6 – 20 people"],
  ["21-50", "21 – 50 people"],
  ["51-200", "51 – 200 people"],
  ["201+", "More than 200 people"],
] as const;
type TeamSize = (typeof teamSizes)[number][0];

const purposes = [
  { value: "product", label: "Product", icon: CubeIcon },
  { value: "engineering", label: "Engineering", icon: SourceCodeIcon },
  { value: "design", label: "Design", icon: Image01Icon },
  { value: "marketing", label: "Marketing", icon: SparklesIcon },
] as const;
type Purpose = (typeof purposes)[number]["value"];

const slugProblems: Record<NonNullable<SlugAvailability["reason"]>, string> = {
  invalid: "Use 2 to 48 lowercase letters, numbers and single hyphens.",
  reserved: "This URL is reserved. Choose another one.",
  taken: "This URL is already taken. Choose another one.",
};

export function CreateWorkspaceScreen({ user }: { user: User }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [customSlug, setCustomSlug] = useState<string>(); // undefined while it follows the name
  const [teamSize, setTeamSize] = useState<TeamSize | "">("");
  const [chosen, setChosen] = useState<Purpose[]>([]);

  const slug = customSlug ?? slugFromName(name);
  const availability = useSlugAvailability(slug);

  const create = useMutation({
    mutationFn: async () => {
      const body = { name: name.trim(), slug, use_cases: chosen, ...(teamSize && { team_size: teamSize }) };
      return (await api.POST("/api/v1/workspaces", { body })).data!;
    },
    onSuccess: async (workspace) => {
      await queryClient.invalidateQueries({ queryKey: ["workspaces"] });
      await navigate({ to: "/$slug/onboarding/invite", params: { slug: workspace.slug } });
    },
  });
  const lostRace = create.error instanceof ApiError && create.error.code === "slug_taken";
  const { errors, formError, check, clear } = useFieldErrors(create.error, lostRace ? { slug: slugProblems.taken } : undefined);
  const slugError = errors.slug ?? (availability?.reason && slugProblems[availability.reason]);
  const address = `${window.location.host}/`;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const found = required({ name, slug }, { name: "Enter a name.", slug: "Enter a URL." });
    if (slug && availability?.reason) found.slug = slugProblems[availability.reason];
    if (check(event, found)) create.mutate();
  };

  return (
    <OnboardingLayout user={user} step={1} title="Create your workspace">
        <form noValidate onSubmit={submit}>
          <OnboardingBody>
            <OnboardingHeading title="Create your workspace">
              A workspace is where your team plans, tracks and ships work together.
            </OnboardingHeading>
            {formError && <Alert title="Couldn't create the workspace">{formError.message}</Alert>}
            <TextField
              label="Workspace name"
              name="name"
              autoComplete="organization"
              maxLength={80}
              value={name}
              error={errors.name}
              onChange={(event) => {
                setName(event.target.value);
                clear("name");
                if (customSlug === undefined) clear("slug");
              }}
            />
            <TextField
              label="Workspace URL"
              name="slug"
              prefix={address}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              maxLength={48}
              value={slug}
              error={slugError}
              help={availability?.available && `✓ ${address}${slug} is available`}
              helpTone="success"
              onChange={(event) => {
                setCustomSlug(event.target.value.toLowerCase());
                clear("slug");
              }}
            />
            <SelectField label="Team size" name="team_size" value={teamSize} onChange={(event) => setTeamSize(event.target.value as TeamSize | "")}>
              <option value="">Optional</option>
              {teamSizes.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </SelectField>
            <fieldset className="flex flex-col gap-2.5">
              <legend className="float-left text-[13px] font-medium">What will your team use Pacetion for?</legend>
              <div className="clear-both flex flex-wrap gap-2">
                {purposes.map(({ value, label, icon }) => {
                  const selected = chosen.includes(value);
                  return (
                    <button
                      key={value}
                      type="button"
                      aria-pressed={selected}
                      onClick={() => setChosen(selected ? chosen.filter((other) => other !== value) : [...chosen, value])}
                      className={`flex h-[34px] items-center gap-1.5 rounded-md px-3 text-[13px] font-medium outline-offset-[-1px] ring-inset ${
                        selected
                          ? "bg-muted text-foreground ring-[1.5px] ring-foreground"
                          : "bg-background text-muted-foreground ring-1 ring-border hover:bg-accent"
                      }`}
                    >
                      <Icon icon={icon} size={14} strokeWidth={1.3} />
                      {label}
                    </button>
                  );
                })}
              </div>
            </fieldset>
          </OnboardingBody>
          <OnboardingFooter>
            <Button type="submit" loading={create.isPending} className="ml-auto">
              Continue
            </Button>
          </OnboardingFooter>
        </form>
    </OnboardingLayout>
  );
}

/** Asks the server about the slug once the user stops typing. Undefined while unknown. */
function useSlugAvailability(slug: string): SlugAvailability | undefined {
  const [settled, setSettled] = useState(slug);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(slug), 300);
    return () => clearTimeout(timer);
  }, [slug]);
  const { data } = useQuery({ ...slugAvailabilityQuery(settled), enabled: settled !== "", staleTime: 5_000 });
  return data?.slug === slug ? data : undefined;
}
