import { Key01Icon, LaptopIcon, Logout01Icon, SmartPhone01Icon } from "@hugeicons/core-free-icons";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { type FormEvent, type ReactNode, useState } from "react";
import { api, ApiError, type Session, type User, type Workspace } from "../../api/client";
import { sessionsQuery, useSendsEmail } from "../../api/queries";
import { Badge } from "../../components/badge";
import { Button } from "../../components/button";
import { Alert } from "../../components/feedback";
import { PasswordField } from "../../components/field";
import { Icon, type IconSvgElement } from "../../components/icon";
import { Modal, ModalActions } from "../../components/modal";
import { useCloud } from "../../cloud";
import { useDemo } from "../../demo";
import { deviceOf } from "../../device";
import { checkNewPassword, minPasswordLength, required, useFieldErrors } from "../../form";
import { isOnline, timeAgo } from "../../time";
import { LoadMore } from "../members/table-parts";
import { Card, SettingsPage } from "./settings-page";

export function SecurityScreen({ user, workspace }: { user: User; workspace: Workspace }) {
  const demo = useDemo();
  const cloud = useCloud();
  const hasPasswords = !demo && !cloud;
  const [changing, setChanging] = useState(false);
  const [changed, setChanged] = useState(false);
  return (
    <SettingsPage
      user={user}
      workspace={workspace}
      title="Security"
      description={hasPasswords ? "Protect your account with a strong password and keep an eye on where you're signed in." : "Keep an eye on where you're signed in."}
    >
      {hasPasswords && (
        <Card title="Password" description="Used together with your email to sign in.">
          {user.has_password ? (
            <div className="pt-1.5">
              <DeviceRow icon={Key01Icon} title="Password" meta={`Last changed ${timeAgo(user.password_changed_at)}`}>
                <Button
                  variant="outline"
                  size="small"
                  onClick={() => {
                    setChanged(false);
                    setChanging(true);
                  }}
                >
                  Change password
                </Button>
              </DeviceRow>
            </div>
          ) : (
            <NoPassword email={user.email} />
          )}
          <p aria-live="polite" className="px-4 pb-3 text-[13px] text-success empty:hidden sm:px-6">
            {changed && "Password changed. All other devices are signed out."}
          </p>
        </Card>
      )}
      <Sessions />
      {changing && (
        <PasswordModal
          user={user}
          onClose={() => setChanging(false)}
          onChanged={() => {
            setChanging(false);
            setChanged(true);
          }}
        />
      )}
    </SettingsPage>
  );
}

/** For somebody who joined with SSO. The link proves that the address is theirs, like for a forgotten password. */
function NoPassword({ email }: { email: string }) {
  const sendsEmail = useSendsEmail();
  const request = useMutation({ mutationFn: () => api.POST("/api/v1/auth/forgot-password", { body: { email } }) });
  return (
    <div className="pt-1.5">
      <DeviceRow
        icon={Key01Icon}
        title="Password"
        meta={`Not set. You sign in with SSO.${sendsEmail ? "" : " To set one, ask the person who manages this server for a link."}`}
      >
        {sendsEmail && !request.isSuccess && (
          <Button variant="outline" size="small" loading={request.isPending} onClick={() => request.mutate()}>
            Set a password
          </Button>
        )}
      </DeviceRow>
      <p aria-live="polite" className="px-4 pb-3 text-[13px] text-success empty:hidden sm:px-6">
        {request.isSuccess && `An email with a link is on its way to ${email}.`}
      </p>
      {request.isError && (
        <div className="px-4 pb-4 sm:px-6">
          <Alert title="Couldn't send the link">{request.error.message}</Alert>
        </div>
      )}
    </div>
  );
}

function DeviceRow({ icon, title, meta, children }: { icon: IconSvgElement; title: string; meta: string; children: ReactNode }) {
  return (
    <div className="flex items-center gap-3.5 border-t border-border px-4 py-3.5 sm:px-6">
      <span className="flex size-9 shrink-0 items-center justify-center rounded-[9px] bg-muted">
        <Icon icon={icon} size={18} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <h3 className="text-[14px] font-medium break-words">{title}</h3>
        <p className="text-[12px] text-muted-foreground">{meta}</p>
      </div>
      {children}
    </div>
  );
}

function Sessions() {
  const queryClient = useQueryClient();
  // Everybody comes from the same place in a demo and in the cloud.
  const demo = useDemo();
  const cloud = useCloud();
  const hasSSO = !demo && !cloud;
  const query = useInfiniteQuery(sessionsQuery);
  const sessions = query.data?.pages.flatMap((page) => page.items) ?? [];
  const end = useMutation({
    /** Without a session, all others end. */
    mutationFn: async (session: Session | null) => {
      if (!session) return void (await api.POST("/api/v1/me/sessions/end-others"));
      try {
        await api.DELETE("/api/v1/me/sessions/{session_id}", { params: { path: { session_id: session.id } } });
      } catch (error) {
        // It has ended already, which is what the user wants.
        if (!(error instanceof ApiError && error.status === 404)) throw error;
      }
    },
    onSettled: () => queryClient.invalidateQueries(sessionsQuery),
  });

  return (
    <Card
      title="Active sessions"
      description="Devices currently signed in to your account."
      action={
        (query.hasNextPage || sessions.some((session) => !session.current)) && (
          <Button variant="destructiveOutline" size="small" icon={Logout01Icon} loading={end.isPending && end.variables === null} onClick={() => end.mutate(null)}>
            Sign out all others
          </Button>
        )
      }
    >
      {(query.error ?? end.error) && (
        <div className="px-4 pt-2 pb-4 sm:px-6">
          <Alert title={end.error ? "Couldn't sign out" : "Couldn't load the sessions"}>{(end.error ?? query.error)?.message}</Alert>
        </div>
      )}
      <ul className="pt-1.5">
        {sessions.map((session) => {
          const device = deviceOf(session.user_agent);
          return (
            <li key={session.id}>
              <DeviceRow
                icon={device.phone ? SmartPhone01Icon : LaptopIcon}
                title={device.name}
                meta={`${session.provider && hasSSO ? "SSO · " : ""}${session.current || isOnline(session.last_used_at) ? "Active now" : `Last used ${timeAgo(session.last_used_at)}`}`}
              >
                {session.current ? (
                  <Badge tone="success" dot>
                    This device
                  </Badge>
                ) : (
                  <Button
                    variant="ghost"
                    size="small"
                    aria-label={`Sign out ${device.name}`}
                    disabled={end.isPending}
                    onClick={() => end.mutate(session)}
                  >
                    Sign out
                  </Button>
                )}
              </DeviceRow>
            </li>
          );
        })}
      </ul>
      {query.hasNextPage && (
        <div className="flex justify-center border-t border-border py-3">
          <LoadMore query={query} />
        </div>
      )}
    </Card>
  );
}

function PasswordModal({ user, onClose, onChanged }: { user: User; onClose: () => void; onChanged: () => void }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const [values, setValues] = useState({ current_password: "", new_password: "", confirmation: "" });
  const change = useMutation({
    mutationFn: () => api.POST("/api/v1/me/password", { body: { current_password: values.current_password, new_password: values.new_password } }),
    onSuccess: async () => {
      onChanged();
      await Promise.all([router.invalidate(), queryClient.invalidateQueries(sessionsQuery)]);
    },
  });
  const wrong = change.error instanceof ApiError && change.error.code === "wrong_password" ? change.error.message : undefined;
  const { errors, formError, check, clear } = useFieldErrors(change.error, wrong ? { current_password: wrong } : undefined);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const found = {
      ...required(values, { current_password: "Enter your current password." }),
      ...checkNewPassword(values, "new_password", "confirmation"),
    };
    if (check(event, found)) change.mutate();
  };
  const field = (name: keyof typeof values) => ({
    name,
    value: values[name],
    error: errors[name],
    maxLength: 200,
    onChange: (event: { target: { value: string } }) => {
      setValues({ ...values, [name]: event.target.value });
      clear(name);
    },
  });

  return (
    <Modal compact title="Change password" description="All your other devices will be signed out." onClose={onClose}>
      <form noValidate onSubmit={submit} className="flex flex-col gap-5">
        {formError && <Alert title="Couldn't change the password">{formError.message}</Alert>}
        {/* Tells password managers which account this is about. */}
        <input type="text" autoComplete="username" value={user.email} readOnly hidden />
        <PasswordField label="Current password" autoComplete="current-password" {...field("current_password")} />
        <PasswordField label="New password" autoComplete="new-password" help={`At least ${minPasswordLength} characters.`} {...field("new_password")} />
        <PasswordField label="Confirm new password" autoComplete="new-password" {...field("confirmation")} />
        <ModalActions>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" loading={change.isPending}>
            Change password
          </Button>
        </ModalActions>
      </form>
    </Modal>
  );
}
