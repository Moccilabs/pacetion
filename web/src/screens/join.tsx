import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useRouter } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, ApiError, type Invitation, type User } from "../api/client";
import { rememberDestination } from "../cloud";
import { Button, buttonClass } from "../components/button";
import { Alert } from "../components/feedback";
import { TextField } from "../components/field";
import { useSignOut } from "../components/sign-out";
import { minPasswordLength, required, useFieldErrors } from "../form";
import type { SSO } from "../paid";
import { roles } from "../roles";
import { useStartSession } from "../session";
import { AuthLayout } from "./auth-layout";
import { Alternative } from "./sign-in";

type JoinProps = {
  /** The part of the address after /invite/ or /join/. */
  token: string;
  /** This page, to come back to after signing in. */
  path: string;
  /** Null when the link no longer works. */
  invitation: Invitation | null;
  user: User | null;
  /** Undefined where people can only use a password. */
  sso: SSO | undefined;
  /** Whether accounts are created with Clerk instead of here. */
  cloud: boolean;
};

export function JoinScreen({ token, path, invitation, user, sso, cloud }: JoinProps) {
  if (!invitation) return <DeadInvite signedIn={user !== null} />;
  if (!user && cloud) {
    return (
      <AuthLayout title={`Join ${invitation.workspace_name}`} description={describe(invitation)}>
        <About invitation={invitation} />
        <Link to="/sign-up" onClick={() => rememberDestination({ next: path, invite: { token, email: invitation.email } })} className={buttonClass({ size: "large" })}>
          Create account
        </Link>
        <SignInInstead path={path} />
      </AuthLayout>
    );
  }
  // A link for anyone names no address, and SSO needs an invite the first time.
  if (!user && sso?.required) {
    return (
      <AuthLayout title={`Join ${invitation.workspace_name}`} description={describe(invitation)}>
        <About invitation={invitation} />
        <sso.Button primary next={path} />
        <SignInInstead path={path} />
      </AuthLayout>
    );
  }
  if (!user) return <CreateAccount token={token} path={path} invitation={invitation} sso={invitation.email ? sso : undefined} />;
  if (invitation.email && invitation.email !== user.email) return <OtherAddress invited={invitation.email} user={user} />;
  return <JoinWithAccount token={token} invitation={invitation} user={user} />;
}

function describe({ invited_by, workspace_name, role }: Invitation) {
  return `${invited_by ? `${invited_by} invited you` : "You're invited"} to join ${workspace_name} as ${roles[role].phrase}.`;
}

/** What the workspace says about itself. */
function About({ invitation }: { invitation: Invitation }) {
  if (!invitation.workspace_description) return null;
  return (
    <p className="rounded-lg border border-border bg-sidebar px-4 py-3 text-[13px] leading-[19px] break-words whitespace-pre-line text-muted-foreground">
      {invitation.workspace_description}
    </p>
  );
}

function DeadInvite({ signedIn }: { signedIn: boolean }) {
  return (
    <AuthLayout
      title="This invite no longer works"
      description="It has expired, was revoked, or has already been used. Ask a workspace admin to send you a new one."
    >
      <Link to={signedIn ? "/" : "/sign-in"} className={buttonClass({ size: "large" })}>
        {signedIn ? "Go to dashboard" : "Go to sign in"}
      </Link>
    </AuthLayout>
  );
}

/** Looks at the invite again when the server says that it was used or revoked in the meantime. */
function useRecheckInvite() {
  const router = useRouter();
  return (error: Error) => {
    if (error instanceof ApiError && error.code === "invite_invalid") void router.invalidate();
  };
}

function SignInInstead({ path }: { path: string }) {
  return (
    <p className="text-center text-[13px] text-muted-foreground">
      Already have an account? <SignInLink path={path} />
    </p>
  );
}

function SignInLink({ path }: { path: string }) {
  return (
    <Link to="/sign-in" search={{ next: path }} className="rounded-sm font-medium text-foreground">
      Sign in
    </Link>
  );
}

function CreateAccount({ token, path, invitation, sso }: { token: string; path: string; invitation: Invitation; sso: SSO | undefined }) {
  const navigate = useNavigate();
  const startSession = useStartSession();
  const recheck = useRecheckInvite();
  const [values, setValues] = useState({ email: invitation.email ?? "", name: "", password: "" });
  const register = useMutation({
    mutationFn: async () => {
      const body = { token, email: values.email.trim(), name: values.name.trim(), password: values.password };
      return (await api.POST("/api/v1/auth/register", { body })).data!;
    },
    onSuccess: async (user) => {
      startSession(user);
      await navigate({ to: "/$slug", params: { slug: invitation.workspace_slug }, replace: true });
    },
    onError: recheck,
  });
  const { errors, formError, check, clear } = useFieldErrors(register.error);
  const hasAccount = register.error instanceof ApiError && register.error.code === "email_taken";

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const found = required(values, { email: "Enter your email.", name: "Enter your name." });
    if (Array.from(values.password).length < minPasswordLength) found.password = `Use at least ${minPasswordLength} characters.`;
    if (check(event, found)) register.mutate();
  };
  const field = (name: keyof typeof values) => ({
    name,
    value: values[name],
    error: errors[name],
    onChange: (event: { target: { value: string } }) => {
      setValues({ ...values, [name]: event.target.value });
      clear(name);
    },
  });

  return (
    <AuthLayout title={`Join ${invitation.workspace_name}`} description={describe(invitation)}>
      <About invitation={invitation} />
      {sso && (
        <Alternative>
          <sso.Button next={path} />
        </Alternative>
      )}
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && (
          <Alert title={hasAccount ? "You already have an account" : "Couldn't create the account"}>
            {hasAccount ? (
              <>
                <SignInLink path={path} /> with this address to join.
              </>
            ) : (
              formError.message
            )}
          </Alert>
        )}
        <TextField label="Email" type="email" autoComplete="username" maxLength={254} readOnly={Boolean(invitation.email)} {...field("email")} />
        <TextField label="Full name" autoComplete="name" maxLength={100} {...field("name")} />
        <TextField
          label="Password"
          type="password"
          autoComplete="new-password"
          maxLength={200}
          help={`At least ${minPasswordLength} characters.`}
          {...field("password")}
        />
        <Button type="submit" size="large" loading={register.isPending}>
          Create account and join
        </Button>
        <SignInInstead path={path} />
      </form>
    </AuthLayout>
  );
}

function JoinWithAccount({ token, invitation, user }: { token: string; invitation: Invitation; user: User }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const recheck = useRecheckInvite();
  const accept = useMutation({
    mutationFn: async () => (await api.POST("/api/v1/invites/accept", { body: { token } })).data!,
    onSuccess: async (workspace) => {
      await queryClient.invalidateQueries({ queryKey: ["workspaces"] });
      await navigate({ to: "/$slug", params: { slug: workspace.slug }, replace: true });
    },
    onError: recheck,
  });
  return (
    <AuthLayout title={`Join ${invitation.workspace_name}`} description={describe(invitation)}>
      <About invitation={invitation} />
      {accept.isError && <Alert title="Couldn't join">{accept.error.message}</Alert>}
      <Button size="large" loading={accept.isPending} onClick={() => accept.mutate()}>
        Join {invitation.workspace_name}
      </Button>
      <OtherAccount user={user} />
    </AuthLayout>
  );
}

function OtherAddress({ invited, user }: { invited: string; user: User }) {
  return (
    <AuthLayout title="This invite is for someone else" description={`It is for ${invited}. To use it, log out and continue with that address.`}>
      <Link to="/" className={buttonClass({ size: "large" })}>
        Go to dashboard
      </Link>
      <OtherAccount user={user} />
    </AuthLayout>
  );
}

/** Logging out here stays on the invite, which then offers to create an account or sign in. */
function OtherAccount({ user }: { user: User }) {
  const router = useRouter();
  const signOut = useSignOut(user, () => router.invalidate());
  return (
    <>
      <p className="text-center text-[13px] break-words text-muted-foreground">
        Signed in as {user.email}.{" "}
        <button type="button" disabled={signOut.isPending} onClick={signOut.start} className="rounded-sm font-medium text-foreground">
          Log out
        </button>
      </p>
      {signOut.error && <Alert title="Couldn't log out">{signOut.error.message}</Alert>}
      {signOut.question}
    </>
  );
}
