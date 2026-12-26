import { ClerkFailed, ClerkLoading, ClerkProvider, SignIn, SignUp, useAuth } from "@clerk/clerk-react";
import { useLocation, useRouter } from "@tanstack/react-router";
import { type ComponentProps, useEffect, useEffectEvent, useState } from "react";
import { Button } from "../components/button";
import { Alert } from "../components/feedback";
import { Waiting } from "./waiting";

// The only file that names Clerk's package. It is a chunk of its own, which nothing but the
// entrance of the cloud loads (E17-REQ-01).

/** What Clerk knows about this browser. */
export type ClerkSession = {
  /** Proves to Pacetion who this is. Null when the session has ended in the meantime. */
  token: () => Promise<string | null>;
  /** Signs out at Clerk, on this browser. */
  end: () => Promise<void>;
};

type FormProps = {
  form: "sign-in" | "sign-up";
  /** Fills the form with the address that somebody was invited with. */
  email: string | undefined;
  /** Called once for each session, also for one that was already there. */
  onSession: (session: ClerkSession) => void;
  /** Called when nobody is signed in at Clerk. */
  onNobody: () => void;
};

export default function ClerkForm({ publishableKey, ...form }: FormProps & { publishableKey: string }) {
  const { history } = useRouter();
  return (
    <ClerkProvider
      publishableKey={publishableKey}
      telemetry={false}
      signInUrl="/sign-in"
      signUpUrl="/sign-up"
      routerPush={(to) => history.push(to)}
      routerReplace={(to) => history.replace(to)}
    >
      <Form {...form} />
      <ClerkFailed>
        <Alert
          title="Couldn't load the form"
          action={
            <Button variant="outline" size="small" onClick={() => window.location.reload()}>
              Try again
            </Button>
          }
        >
          Our sign-in service doesn't answer. Check your connection, and that nothing in your browser blocks it.
        </Alert>
      </ClerkFailed>
    </ClerkProvider>
  );
}

function Form({ form, email, onSession, onNobody }: FormProps) {
  const { isLoaded, sessionId, getToken, signOut } = useAuth();
  const start = useEffectEvent(() => onSession({ token: () => getToken({ skipCache: true }), end: () => signOut(() => {}) }));
  const nobody = useEffectEvent(onNobody);
  useEffect(() => {
    if (sessionId) start();
    else if (isLoaded) nobody();
  }, [isLoaded, sessionId]);

  // Clerk puts its later steps behind a #. Only the first one has its title in the page already.
  const isFirstStep = useLocation({ select: ({ hash }) => hash === "" });
  const colors = useColors();
  // It stops loading without being loaded when that fails.
  if (!isLoaded) {
    return (
      <ClerkLoading>
        <Waiting />
      </ClerkLoading>
    );
  }
  if (sessionId) return null;
  const path = `/${form}`;
  const props = {
    routing: "hash",
    fallback: <Waiting />,
    // Pacetion opens the next page by itself, once it has a session of its own.
    forceRedirectUrl: path,
    signInForceRedirectUrl: path,
    signUpForceRedirectUrl: path,
    ...(email && { initialValues: { emailAddress: email } }),
    appearance: {
      variables: { ...colors, fontFamily: "inherit", fontSize: "14px", borderRadius: "8px" },
      elements: {
        rootBox: { width: "100%" },
        cardBox: { width: "100%", maxWidth: "none", boxShadow: "none", border: `1px solid ${colors.colorBorder}`, borderRadius: "12px" },
        card: { boxShadow: "none" },
        // The page has these two itself.
        footerAction: { display: "none" },
        ...(isFirstStep && { header: { display: "none" } }),
      },
    },
  } satisfies ComponentProps<typeof SignIn> & ComponentProps<typeof SignUp>;
  return form === "sign-in" ? <SignIn {...props} /> : <SignUp {...props} />;
}

/** Clerk computes shades of these, so it needs values instead of the variables of styles.css. */
function useColors() {
  const [colors, setColors] = useState(readColors);
  useEffect(() => {
    const scheme = window.matchMedia("(prefers-color-scheme: dark)");
    const change = () => setColors(readColors());
    scheme.addEventListener("change", change);
    return () => scheme.removeEventListener("change", change);
  }, []);
  return colors;
}

function readColors() {
  const probe = document.body.appendChild(document.createElement("span"));
  const color = (name: string) => {
    probe.style.color = `var(--${name})`;
    return getComputedStyle(probe).color;
  };
  const colors = {
    colorPrimary: color("primary"),
    colorPrimaryForeground: color("primary-foreground"),
    colorForeground: color("foreground"),
    colorMutedForeground: color("muted-foreground"),
    colorMuted: color("muted"),
    colorNeutral: color("foreground"),
    colorBackground: color("background"),
    colorInput: color("background"),
    colorInputForeground: color("foreground"),
    colorBorder: color("border"),
    colorRing: color("ring"),
    colorDanger: color("destructive"),
    colorSuccess: color("success"),
    colorWarning: color("warning"),
  };
  probe.remove();
  return colors;
}
