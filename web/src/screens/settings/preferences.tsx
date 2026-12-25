import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useState } from "react";
import { api, type User, type Workspace } from "../../api/client";
import { meQuery } from "../../api/queries";
import { Alert } from "../../components/feedback";
import { applyTheme, endChoice, startChoice, type Theme, type ThemeChoice } from "../../theme";
import { Card, SettingsPage } from "./settings-page";

const themes: { value: Theme; label: string; background: string; line: string }[] = [
  { value: "light", label: "Light", background: "bg-preview-light", line: "bg-preview-light-line" },
  { value: "dark", label: "Dark", background: "bg-preview-dark", line: "bg-preview-dark-line" },
  { value: "system", label: "System", background: "bg-preview-system", line: "bg-preview-system-line" },
];

export function PreferencesScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [picked, setPicked] = useState<ThemeChoice>(); // until it is saved
  const change = useMutation({
    scope: { id: "theme" },
    mutationFn: async ({ theme }: ThemeChoice) => (await api.PATCH("/api/v1/me", { body: { theme } })).data!,
    onSuccess: async (saved, choice) => {
      endChoice(choice);
      queryClient.setQueryData(meQuery.queryKey, saved);
      await router.invalidate();
    },
    onError: (_error, choice) => {
      endChoice(choice);
      applyTheme(queryClient.getQueryData(meQuery.queryKey)?.theme ?? user.theme);
    },
    onSettled: (_saved, _error, choice) => setPicked((latest) => (latest === choice ? undefined : latest)),
  });
  const chosen = picked?.theme ?? user.theme;
  const choose = (theme: Theme) => {
    const choice = { theme };
    startChoice(choice);
    setPicked(choice);
    change.mutate(choice);
  };

  return (
    <SettingsPage user={user} workspace={workspace} title="Preferences" description="Personalise how Pacetion looks and behaves for you.">
      <Card title="Appearance" description="Pick a theme. System follows your OS setting." divided>
        <div className="flex flex-col gap-4 p-5">
          {change.isError && <Alert title="Couldn't save the theme">{change.error.message}</Alert>}
          <fieldset className="flex flex-col gap-3 sm:flex-row">
            <legend className="sr-only">Theme</legend>
            {themes.map(({ value, label, background, line }) => (
              <label key={value} className="flex flex-1 cursor-pointer flex-col gap-2 text-[14px] font-medium">
                <span
                  aria-hidden
                  className={`flex h-21 flex-col gap-1.5 rounded-[10px] p-3 ${background} ${chosen === value ? "ring-2 ring-foreground" : "ring-1 ring-border"}`}
                >
                  <span className={`h-2 w-[60px] rounded-[4px] ${line}`} />
                  <span className={`h-2 w-[90px] rounded-[4px] opacity-50 ${line}`} />
                  <span className={`h-2 w-10 rounded-[4px] opacity-30 ${line}`} />
                </span>
                <span className="flex items-center gap-2">
                  <input
                    type="radio"
                    name="theme"
                    value={value}
                    checked={chosen === value}
                    onChange={() => choose(value)}
                    className="size-4 shrink-0 cursor-pointer appearance-none rounded-full border border-input bg-background outline-none checked:border-foreground checked:bg-foreground checked:shadow-[inset_0_0_0_3px_var(--background)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                  />
                  {label}
                </span>
              </label>
            ))}
          </fieldset>
        </div>
      </Card>
    </SettingsPage>
  );
}
