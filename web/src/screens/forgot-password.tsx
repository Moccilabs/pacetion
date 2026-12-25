import { useMutation } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api } from "../api/client";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { TextField } from "../components/field";
import { required, useFieldErrors } from "../form";
import { AuthLayout } from "./auth-layout";

const title = "Reset your password";

export function BackToSignIn() {
  return (
    <Link to="/sign-in" className="self-center rounded-sm text-[13px] font-medium">
      Back to sign in
    </Link>
  );
}

/** Without SMTP nobody gets an email, so the page says who can help instead. */
export function ForgotPasswordScreen({ sendsEmail }: { sendsEmail: boolean }) {
  if (sendsEmail) return <RequestLink />;
  return (
    <AuthLayout
      title={title}
      description="Email isn't set up on this server. Ask the admin of this installation for a reset link. The link works for 1 hour."
    >
      <div className="flex flex-col gap-2 rounded-lg border border-border bg-sidebar p-4 text-[13px] leading-[19px] text-muted-foreground">
        <p>They get the link by running this on the server:</p>
        <code className="font-mono text-[12px] break-words text-foreground">pacetion reset-password you@company.com</code>
      </div>
      <BackToSignIn />
    </AuthLayout>
  );
}

function RequestLink() {
  const [email, setEmail] = useState("");
  const request = useMutation({
    mutationFn: async (address: string) => {
      await api.POST("/api/v1/auth/forgot-password", { body: { email: address } });
      return address;
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(request.error);

  if (request.data) {
    return (
      <AuthLayout
        title="Check your email"
        description={`If ${request.data} has an account, a link is on its way. It works for 1 hour, and only the newest one counts.`}
      >
        <BackToSignIn />
      </AuthLayout>
    );
  }
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, required({ email }, { email: "Enter your email." }))) request.mutate(email.trim());
  };
  return (
    <AuthLayout title={title} description="Enter your email. If an account exists, we'll send a link that works for 1 hour.">
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && <Alert title="Couldn't send the link">{formError.message}</Alert>}
        <TextField
          label="Email"
          name="email"
          type="email"
          autoComplete="username"
          maxLength={254}
          value={email}
          error={errors.email}
          onChange={(event) => {
            setEmail(event.target.value);
            clear("email");
          }}
        />
        <Button type="submit" size="large" loading={request.isPending}>
          Send reset link
        </Button>
        <BackToSignIn />
      </form>
    </AuthLayout>
  );
}
