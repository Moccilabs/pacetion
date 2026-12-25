import { useMutation } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useState } from "react";
import { api, ApiError } from "../api/client";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { Checkbox, PasswordField, TextField } from "../components/field";
import { required, useFieldErrors } from "../form";
import type { SSO } from "../paid";
import { useStartSession } from "../session";
import { AuthLayout } from "./auth-layout";

/** `sso` is undefined where people can only use a password. */
export function SignInScreen({ next, sso }: { next: string | undefined; sso: SSO | undefined }) {
  const [withPassword, setWithPassword] = useState(false);
  const [refusal, setRefusal] = useState<string>();
  if (sso && (sso.required || refusal) && !withPassword) {
    return (
      <AuthLayout title="Welcome back" description="Sign in with your company account to continue.">
        {refusal && <Alert title="Your password doesn't work here">{refusal}</Alert>}
        <sso.Button primary next={next} />
        <button type="button" onClick={() => setWithPassword(true)} className="self-center rounded-sm text-[13px] font-medium">
          Sign in with a password
        </button>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout title="Welcome back" description="Sign in to continue to your workspace.">
      {sso && !withPassword && (
        <Alternative>
          <sso.Button next={next} />
        </Alternative>
      )}
      <PasswordForm
        next={next}
        onRefused={(message) => {
          setRefusal(message);
          setWithPassword(false);
        }}
      />
    </AuthLayout>
  );
}

/** Something above a form that does the same in another way. */
export function Alternative({ children }: { children: ReactNode }) {
  return (
    <>
      {children}
      <div className="flex items-center gap-3 text-[11px] font-medium tracking-[0.5px] text-muted-foreground">
        <span className="h-px flex-1 bg-border" />
        OR
        <span className="h-px flex-1 bg-border" />
      </div>
    </>
  );
}

/** `onRefused` is for the right password of somebody who has to use SSO. */
function PasswordForm({ next, onRefused }: { next: string | undefined; onRefused: (message: string) => void }) {
  const router = useRouter();
  const startSession = useStartSession();
  const [values, setValues] = useState({ email: "", password: "" });
  const [remember, setRemember] = useState(true);
  const signIn = useMutation({
    mutationFn: async () => (await api.POST("/api/v1/auth/login", { body: { ...values, email: values.email.trim(), remember } })).data!,
    onSuccess: (user) => {
      startSession(user);
      router.history.replace(next ?? "/");
    },
    onError: (error) => {
      if (error instanceof ApiError && error.code === "sso_required") onRefused(error.message);
      setValues((current) => ({ ...current, password: "" }));
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(signIn.error);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required(values, { email: "Enter your email.", password: "Enter your password." }))) signIn.mutate();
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
  const wrong = signIn.error instanceof ApiError && signIn.error.code === "invalid_credentials";

  return (
    <form noValidate onSubmit={submit} className="flex flex-col gap-5">
      {formError && (
        <Alert title={wrong ? "Wrong email or password" : "Couldn't sign in"}>
          {wrong ? "Check both and try again." : formError.message}
        </Alert>
      )}
      <TextField label="Email" type="email" autoComplete="username" maxLength={254} {...field("email")} />
      <PasswordField label="Password" autoComplete="current-password" maxLength={200} {...field("password")} />
      <div className="flex items-center justify-between gap-3">
        <Checkbox label="Remember me" checked={remember} onChange={(event) => setRemember(event.target.checked)} />
        <Link to="/forgot-password" className="rounded-sm text-[13px] font-medium text-info">
          Forgot password?
        </Link>
      </div>
      <Button type="submit" size="large" loading={signIn.isPending}>
        Sign in
      </Button>
    </form>
  );
}
