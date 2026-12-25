import { useMutation } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, ApiError } from "../api/client";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { TextField } from "../components/field";
import { type FieldErrors, required, useFieldErrors } from "../form";
import { useStartSession } from "../session";
import { AuthLayout } from "./auth-layout";

const minPasswordLength = 10;

type Values = { token: string; name: string; email: string; password: string };

function validate(values: Values): FieldErrors {
  const errors = required(values, {
    token: "Paste the setup token.",
    name: "Enter your name.",
    email: "Enter your email.",
  });
  if (Array.from(values.password).length < minPasswordLength) errors.password = `Use at least ${minPasswordLength} characters.`;
  return errors;
}

export function SetupScreen() {
  const navigate = useNavigate();
  const startSession = useStartSession();
  const [values, setValues] = useState<Values>({ token: "", name: "", email: "", password: "" });
  const setup = useMutation({
    mutationFn: async (body: Values) => (await api.POST("/api/v1/setup", { body })).data!,
    onSuccess: async (user) => {
      startSession(user);
      await navigate({ to: "/create-workspace", replace: true });
    },
  });
  const badToken = setup.error instanceof ApiError && setup.error.code === "setup_token_invalid";
  const { errors, formError, check, clear } = useFieldErrors(setup.error, badToken ? { token: setup.error!.message } : undefined);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const body = { ...values, token: values.token.trim(), name: values.name.trim(), email: values.email.trim() };
    if (check(event, validate(body))) setup.mutate(body);
  };
  const field = (name: keyof Values) => ({
    name,
    value: values[name],
    error: errors[name],
    onChange: (event: { target: { value: string } }) => {
      setValues({ ...values, [name]: event.target.value });
      clear(name);
    },
  });

  return (
    <AuthLayout title="Set up Pacetion" description="Create the first account. It becomes the admin of this installation.">
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && <Alert title="Couldn't create the account">{formError.message}</Alert>}
        <TextField
          label="Setup token"
          placeholder="Paste the token"
          help="Printed in the server log when Pacetion starts."
          autoComplete="off"
          spellCheck={false}
          {...field("token")}
        />
        <TextField label="Full name" autoComplete="name" maxLength={100} {...field("name")} />
        <TextField label="Email" type="email" autoComplete="email" maxLength={254} {...field("email")} />
        <TextField
          label="Password"
          type="password"
          autoComplete="new-password"
          maxLength={200}
          help={`At least ${minPasswordLength} characters.`}
          {...field("password")}
        />
        <Button type="submit" size="large" loading={setup.isPending}>
          Create account
        </Button>
      </form>
    </AuthLayout>
  );
}
