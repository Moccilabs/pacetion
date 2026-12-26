// Takes the place of the script of Clerk in the browser tests. It has the part of window.Clerk that
// @clerk/clerk-react uses, and a plain form without any of the checks of the real one.
(() => {
  const script = document.currentScript;
  const host = new URL(script.src).origin;
  const listeners = new Set();
  const forms = new Map(); // by node

  /** Sends a form, because that needs no permission from the server first. */
  async function send(path, fields) {
    const answer = await fetch(`${host}/v1/client${path}`, { method: fields ? "POST" : "GET", credentials: "include", body: fields && new URLSearchParams(fields) });
    const body = await answer.json();
    if (!answer.ok) throw new Error(body.message ?? `status ${answer.status}`);
    return body;
  }

  const clerk = {
    loaded: false,
    version: "fake",
    client: null,
    session: null,
    user: null,
    organization: null,
    options: {},

    async load(options) {
      if (clerk.loaded) return;
      clerk.options = options ?? {};
      take(await send(""));
      clerk.loaded = true;
      tell();
    },
    addListener(listener) {
      listeners.add(listener);
      if (clerk.loaded) listener(state());
      return () => listeners.delete(listener);
    },
    async signOut(first) {
      await send("/sign_out", {});
      take({});
      tell();
      if (typeof first === "function") await first();
    },
    navigate: async (to) => clerk.options.routerPush?.(to),
    mountSignIn: (node, props) => mount(node, props, "SignIn"),
    mountSignUp: (node, props) => mount(node, props, "SignUp"),
    unmountSignIn: (node) => unmount(node),
    unmountSignUp: (node) => unmount(node),
    __unstable__updateProps() {},
  };
  const state = () => ({ client: clerk.client, session: clerk.session, user: clerk.user, organization: null });
  const tell = () => listeners.forEach((listener) => listener(state()));

  function take(answer) {
    clerk.client = {};
    clerk.user = answer.user_id ? { id: answer.user_id, primaryEmailAddress: { emailAddress: answer.email } } : null;
    clerk.session = answer.session_id
      ? {
          id: answer.session_id,
          status: "active",
          user: clerk.user,
          lastActiveToken: { jwt: { claims: { sid: answer.session_id, sub: answer.user_id } } },
          getToken: async () => (await send("/token", {}).catch(() => ({ jwt: null }))).jwt,
        }
      : null;
  }

  const element = (tag, properties = {}, ...children) => {
    const made = Object.assign(document.createElement(tag), properties);
    made.append(...children);
    return made;
  };
  const line = "1px solid light-dark(#d8d5cf, #3a3b40)";
  const input = (name, label, type, extra = {}) =>
    element(
      "label",
      { style: "display:grid;gap:6px;font:500 13px/1.4 inherit;min-width:0" },
      label,
      Object.assign(element("input", { name, type, required: name !== "last_name" }), extra, {
        style: `height:36px;min-width:0;padding:0 10px;border:${line};border-radius:6px;background:transparent;color:inherit;font:inherit`,
      }),
    );

  function mount(node, props = {}, component) {
    const signUp = component === "SignUp";
    const problem = element("p", { role: "alert", hidden: true, style: "margin:0;color:light-dark(#b42318,#ff8a80);font-size:13px" });
    const form = element(
      "form",
      { style: `box-sizing:border-box;display:grid;gap:14px;width:100%;padding:20px;border:${line};border-radius:10px;font-size:13px` },
      ...(signUp ? [element("div", { style: "display:grid;grid-template-columns:1fr 1fr;gap:12px" }, input("first_name", "First name", "text"), input("last_name", "Last name", "text"))] : []),
      input("email", "Email address", "email", { value: props.initialValues?.emailAddress ?? "" }),
      input("password", "Password", "password"),
      problem,
      element("button", { type: "submit", textContent: "Continue", style: "height:36px;border:0;border-radius:6px;background:#1c1d20;color:#fff;font:600 13px inherit;cursor:pointer" }),
    );
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      problem.hidden = true;
      try {
        take(await send(signUp ? "/sign_ups" : "/sign_ins", Object.fromEntries(new FormData(form))));
      } catch (error) {
        problem.textContent = error.message;
        problem.hidden = false;
        return;
      }
      tell();
      if (props.forceRedirectUrl) await clerk.navigate(props.forceRedirectUrl);
    });
    // @clerk/clerk-react waits until there is something in the part with this attribute.
    node.replaceChildren(form);
    forms.set(node, form);
  }

  function unmount(node) {
    forms.get(node)?.remove();
    forms.delete(node);
  }

  window.Clerk = clerk;
})();
