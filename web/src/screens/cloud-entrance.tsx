import { useMutation } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { lazy, Suspense } from "react";
import { api, ApiError } from "../api/client";
import type { ClerkSession } from "../clerk/clerk-form";
import { Waiting } from "../clerk/waiting";
import { destination, forgetDestination, mustSignOutAtClerk, signedOutAtClerk } from "../cloud";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { useStartSession } from "../session";
import { AuthLayout } from "./auth-layout";

// Clerk's package is only for this page (E17-REQ-01).
const ClerkForm = lazy(() => import("../clerk/clerk-form"));

const texts = {
  "sign-in": {
    title: "Welcome back",
    description: "Sign in to continue to your workspace.",
    problem: "Couldn't sign in",
    other: { question: "Don't have an account?", to: "/sign-up", label: "Sign up" },
  },
  "sign-up": {
    title: "Start with Pacetion",
    description: "Free for small teams. No server and no card needed.",
    problem: "Couldn't create the account",
    other: { question: "Already have an account?", to: "/sign-in", label: "Sign in" },
  },
} as const;

/** Refusals that stay the same for this person at Clerk, so somebody else has to sign in there. */
const final = new Set(["email_in_use", "email_not_verified", "account_closed", "clerk_token_invalid"]);

/** Signing in and signing up in the cloud. Clerk says who it is, and the server then makes a session like any other. */
export function CloudEntrance({ form, publishableKey }: { form: "sign-in" | "sign-up"; publishableKey: string }) {
  const router = useRouter();
  const startSession = useStartSession();
  const enter = useMutation({
    mutationFn: async (session: ClerkSession) => {
      const created = await exchange(session);
      // The form is there again.
      if (created === undefined) return undefined;
      const user = (await api.GET("/api/v1/me")).data!;
      const { next = "/", invite } = destination();
      // Somebody who signed up for an invite has said yes to it. Its page explains what is wrong when that fails.
      return { user, page: (created && invite && (await join(invite.token))) || next };
    },
    onSuccess: (entered) => {
      if (!entered) return;
      forgetDestination();
      startSession(entered.user);
      router.history.replace(entered.page);
    },
  });
  const leave = useMutation({
    mutationFn: (session: ClerkSession) => session.end(),
    onSuccess: () => enter.reset(),
  });

  const text = texts[form];
  const code = enter.error instanceof ApiError ? enter.error.code : undefined;
  const inUse = code === "email_in_use";
  const isBusy = enter.isPending || enter.data !== undefined;
  const showsForm = !isBusy && !enter.error;
  return (
    <AuthLayout oneLine={inUse} title={inUse ? "This email already has an account" : text.title} description={inUse ? enter.error!.message : text.description}>
      {isBusy && <Waiting />}
      {inUse && (
        <Button size="large" loading={leave.isPending} onClick={() => leave.mutate(enter.variables!)}>
          Sign in another way
        </Button>
      )}
      {enter.error && !inUse && (
        <Alert
          title={text.problem}
          action={
            <Button
              variant="outline"
              size="small"
              loading={leave.isPending}
              onClick={() => (code && final.has(code) ? leave.mutate(enter.variables!) : enter.mutate(enter.variables!))}
            >
              {code && final.has(code) ? "Use another account" : "Try again"}
            </Button>
          }
        >
          {enter.error.message}
        </Alert>
      )}
      {leave.isError && <Alert title="Couldn't sign out">Check your connection and try again.</Alert>}
      <Suspense fallback={<Waiting />}>
        <ClerkForm publishableKey={publishableKey} form={form} email={destination().invite?.email} onSession={enter.mutate} onNobody={signedOutAtClerk} />
      </Suspense>
      {showsForm && (
        <p className="text-center text-[13px] text-muted-foreground">
          {text.other.question}{" "}
          <Link to={text.other.to} className="rounded-sm font-medium text-foreground">
            {text.other.label}
          </Link>
        </p>
      )}
    </AuthLayout>
  );
}

/** Says whether the account is new. Undefined when the session at Clerk is one that has ended here, for example by signing out. */
async function exchange(session: ClerkSession): Promise<boolean | undefined> {
  const token = mustSignOutAtClerk() ? null : await session.token();
  try {
    if (token) return (await api.POST("/api/v1/auth/clerk", { body: { token } })).data!.created;
  } catch (error) {
    if (!(error instanceof ApiError && error.code === "session_ended")) throw error;
  }
  await session.end();
  return undefined;
}

/** Accepts an invite, and returns the page of its workspace. */
async function join(token: string): Promise<string | undefined> {
  try {
    return `/${(await api.POST("/api/v1/invites/accept", { body: { token } })).data!.slug}`;
  } catch {
    return undefined;
  }
}
