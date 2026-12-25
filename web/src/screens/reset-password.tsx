import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { api, ApiError } from "../api/client";
import { resetLinkQuery } from "../api/queries";
import { Button, buttonClass } from "../components/button";
import { Alert } from "../components/feedback";
import { PasswordField } from "../components/field";
import { checkNewPassword, minPasswordLength, useFieldErrors } from "../form";
import { AuthLayout } from "./auth-layout";
import { BackToSignIn } from "./forgot-password";

/** `works` is whether the link was still good when the page was opened. */
export function ResetPasswordScreen({ token, works }: { token: string; works: boolean | "sso_required" }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [values, setValues] = useState({ password: "", confirmation: "" });
  const reset = useMutation({
    mutationFn: async () => (await api.POST("/api/v1/auth/reset-password", { body: { token, password: values.password } })).data!,
    // Every session has ended, also the one of this browser.
    onSuccess: () => queryClient.clear(),
    onError: (error) => {
      if (!(error instanceof ApiError && (error.code === "reset_invalid" || error.code === "sso_required"))) return;
      queryClient.setQueryData(resetLinkQuery(token).queryKey, error.code === "sso_required" && error.code);
      void router.invalidate();
    },
  });
  const { errors, formError, check, clear } = useFieldErrors(reset.error);

  if (reset.isSuccess) {
    return (
      <AuthLayout
        title={reset.data.sso_required ? "Password saved" : "Password changed"}
        description={
          reset.data.sso_required
            ? "Your organization signs in with SSO. Choose “Continue with SSO” on the next page, and enter this password when Pacetion asks for it."
            : "You are signed out on every device. Sign in with your new password."
        }
      >
        <Link to="/sign-in" className={buttonClass({ size: "large" })}>
          Go to sign in
        </Link>
      </AuthLayout>
    );
  }
  if (works === "sso_required") {
    return (
      <AuthLayout title="You don't need a password" description="Your organization signs in with SSO now. Use your company account to continue.">
        <Link to="/sign-in" className={buttonClass({ size: "large" })}>
          Go to sign in
        </Link>
      </AuthLayout>
    );
  }
  if (!works) {
    return (
      <AuthLayout title="This link no longer works" description="It has expired, was already used, or was replaced by a newer one.">
        <Link to="/forgot-password" className={buttonClass({ size: "large" })}>
          Get a new link
        </Link>
        <BackToSignIn />
      </AuthLayout>
    );
  }
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (check(event, checkNewPassword(values, "password", "confirmation"))) reset.mutate();
  };
  const field = (name: keyof typeof values) => ({
    name,
    value: values[name],
    error: errors[name],
    maxLength: 200,
    autoComplete: "new-password",
    onChange: (event: { target: { value: string } }) => {
      setValues({ ...values, [name]: event.target.value });
      clear(name);
    },
  });
  return (
    <AuthLayout title="Choose a new password" description="You'll be signed out on every device.">
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && <Alert title="Couldn't save the password">{formError.message}</Alert>}
        <PasswordField label="New password" help={`At least ${minPasswordLength} characters.`} {...field("password")} />
        <PasswordField label="Confirm new password" {...field("confirmation")} />
        <Button type="submit" size="large" loading={reset.isPending}>
          Save new password
        </Button>
      </form>
    </AuthLayout>
  );
}
