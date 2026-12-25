import { useMutation } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, ApiError } from "../api/client";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { Checkbox, PasswordField, TextField } from "../components/field";
import { required, useFieldErrors } from "../form";
import { useStartSession } from "../session";
import { AuthLayout } from "./auth-layout";

export function SignInScreen({ next }: { next: string | undefined }) {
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
    onError: () => setValues((current) => ({ ...current, password: "" })),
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
    <AuthLayout title="Welcome back" description="Sign in to continue to your workspace.">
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
    </AuthLayout>
  );
}
