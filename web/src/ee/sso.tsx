import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useRouter } from "@tanstack/react-router";
import { type FormEvent, useEffect, useEffectEvent, useState } from "react";
import { Button, buttonClass } from "../components/button";
import { Alert, PageLoading } from "../components/feedback";
import { PasswordField } from "../components/field";
import { required, useFieldErrors } from "../form";
import { AuthLayout } from "../screens/auth-layout";
import { BackToSignIn } from "../screens/forgot-password";
import { codeOf } from "../screens/settings/use-workspace-settings";
import { safeNext } from "../session";
import { leave } from "./leave";
import { paidApi } from "./queries";

const backPage = "/sign-in/sso/back";
const storageKey = "pacetion.after-sso";

/** The address of an invite is a secret, so it waits in this tab instead of on the server. */
function targetFor(next: string | undefined) {
  sessionStorage.removeItem(storageKey);
  if (!next || !/^\/(invite|join)\//.test(next)) return next ?? "/";
  sessionStorage.setItem(storageKey, next);
  return backPage;
}

export function ContinueWithSSO({ next, primary = false }: { next: string | undefined; primary?: boolean }) {
  const start = useMutation({
    mutationFn: async () => (await paidApi.POST("/api/v1/auth/saml/start", { body: { target: targetFor(next) } })).data!,
    onSuccess: ({ url }) => leave(url),
  });
  // Somebody who goes back finds this page as they left it, with a button that waits.
  const wake = useEffectEvent((event: PageTransitionEvent) => event.persisted && start.reset());
  useEffect(() => {
    const listener = (event: PageTransitionEvent) => void wake(event);
    window.addEventListener("pageshow", listener);
    return () => window.removeEventListener("pageshow", listener);
  }, []);
  return (
    <>
      {start.isError && <Alert title="Couldn't continue with SSO">{start.error.message}</Alert>}
      <Button variant={primary ? "default" : "outline"} size="large" loading={start.isPending || start.isSuccess} onClick={() => start.mutate()}>
        Continue with SSO
      </Button>
    </>
  );
}

/** Goes on to the page that waited in this tab. */
export function ComeBack() {
  const router = useRouter();
  const goOn = useEffectEvent(() => {
    const next = safeNext(sessionStorage.getItem(storageKey));
    sessionStorage.removeItem(storageKey);
    router.history.replace(next ?? "/");
  });
  useEffect(() => goOn(), []);
  return <PageLoading />;
}

/** What the server says about the sign-in. It stands behind the #, so that no log gets it. */
function useResult() {
  const values = new URLSearchParams(useLocation({ select: (location) => location.hash }));
  return { reason: values.get("reason") ?? "", email: values.get("email") ?? "" };
}

/** For the first sign-in of somebody who has an account already. */
export function ConnectScreen() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const { email } = useResult();
  const [password, setPassword] = useState("");
  const connect = useMutation({
    mutationFn: async () => (await paidApi.POST("/api/v1/auth/saml/connect", { body: { password } })).data!,
    onSuccess: ({ target }) => {
      queryClient.clear();
      router.history.replace(safeNext(target) ?? "/");
    },
    onError: () => setPassword(""),
  });
  const wrong = codeOf(connect.error) === "wrong_password" ? "This is not the password of that account." : undefined;
  const { errors, formError, check, clear } = useFieldErrors(connect.error, wrong ? { password: wrong } : undefined);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required({ password }, { password: "Enter your password." }))) connect.mutate();
  };
  return (
    <AuthLayout
      title="Connect your account"
      description={`${email || "This address"} already has a Pacetion account. Enter its password once, and from then on you can sign in with SSO.`}
    >
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && <Alert title="Couldn't connect the account">{formError.message}</Alert>}
        {/* Tells password managers which account this is about. */}
        <input type="text" autoComplete="username" value={email} readOnly hidden />
        <PasswordField
          label="Password"
          name="password"
          autoComplete="current-password"
          maxLength={200}
          value={password}
          error={errors.password}
          onChange={(event) => {
            setPassword(event.target.value);
            clear("password");
          }}
        />
        <Button type="submit" size="large" loading={connect.isPending}>
          Connect and sign in
        </Button>
        <BackToSignIn />
      </form>
    </AuthLayout>
  );
}

/** Why somebody is not signed in. The server's log has the technical details. */
const refusals: Record<string, { title: string; description: (email: string) => string }> = {
  no_invite: {
    title: "You need an invite first",
    description: (email) => `Your company account works, but nobody has invited ${email || "you"} to a workspace yet. Ask an admin for an invite, then sign in again.`,
  },
  no_email: {
    title: "We don't know who you are yet",
    description: () => "Your company account works, but it didn't tell us your email address. Ask the admin of this installation for help.",
  },
  taken: {
    title: "This account is already connected",
    description: (email) => `The Pacetion account of ${email || "this address"} belongs to another company account. If it is yours and has no password yet, choose “Forgot password?” to set one, then continue with SSO.`,
  },
  denied: {
    title: "Your company account can't be used",
    description: () => "Your company's sign-in didn't let you in. Your account there may be turned off. Ask the people who manage it.",
  },
  expired: {
    title: "This sign-in is no longer valid",
    description: () => "It took too long, or it was started in another browser. Go back and try again.",
  },
};
const otherRefusal = {
  title: "Couldn't sign you in",
  description: () => "We couldn't accept the answer from your company's sign-in. Try again. If it happens again, tell the admin of this installation.",
};

export function RefusedScreen() {
  const { reason, email } = useResult();
  const { title, description } = (Object.hasOwn(refusals, reason) && refusals[reason]) || otherRefusal;
  return (
    <AuthLayout title={title} description={description(email)}>
      <Link to="/sign-in" className={buttonClass({ size: "large" })}>
        Back to sign in
      </Link>
      {reason === "taken" && (
        <Link to="/forgot-password" className="self-center rounded-sm text-[13px] font-medium">
          Forgot password?
        </Link>
      )}
    </AuthLayout>
  );
}
