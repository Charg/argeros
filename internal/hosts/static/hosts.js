// Passkey prompts for the hosts' pages. A button with data-passkey="get" (sign in) or "create"
// (add a passkey) posts to its data-begin URL for the options, asks the browser for the passkey,
// posts the answer to data-finish, and goes where the answer's "redirect" says.
"use strict";

(() => {
  const bytes = (s) => {
    const b64 = s.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (s.length % 4)) % 4);
    return Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)).buffer;
  };
  const b64url = (buf) =>
    btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");

  // Options from JSON, for browsers without PublicKeyCredential.parse*OptionsFromJSON.
  const decode = (kind, o) => {
    if (kind === "get" && PublicKeyCredential.parseRequestOptionsFromJSON) {
      return PublicKeyCredential.parseRequestOptionsFromJSON(o);
    }
    if (kind === "create" && PublicKeyCredential.parseCreationOptionsFromJSON) {
      return PublicKeyCredential.parseCreationOptionsFromJSON(o);
    }
    const ids = (list) => (list || []).map((c) => ({ ...c, id: bytes(c.id) }));
    const out = { ...o, challenge: bytes(o.challenge) };
    if (o.user) out.user = { ...o.user, id: bytes(o.user.id) };
    if (o.allowCredentials) out.allowCredentials = ids(o.allowCredentials);
    if (o.excludeCredentials) out.excludeCredentials = ids(o.excludeCredentials);
    return out;
  };

  const encode = (cred) => {
    try {
      if (cred.toJSON) return cred.toJSON();
    } catch {
      // Fall through to doing it by hand.
    }
    const r = cred.response;
    const response = { clientDataJSON: b64url(r.clientDataJSON) };
    if (r.attestationObject) {
      response.attestationObject = b64url(r.attestationObject);
      if (r.getTransports) response.transports = r.getTransports();
    } else {
      response.authenticatorData = b64url(r.authenticatorData);
      response.signature = b64url(r.signature);
      if (r.userHandle) response.userHandle = b64url(r.userHandle);
    }
    return {
      id: cred.id,
      rawId: b64url(cred.rawId),
      type: cred.type,
      authenticatorAttachment: cred.authenticatorAttachment || undefined,
      clientExtensionResults: cred.getClientExtensionResults(),
      response,
    };
  };

  const post = async (url, body) => {
    const res = await fetch(url, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (res.status === 429) throw new Error("Too many attempts, try again in a minute.");
    if (!res.ok) throw new Error((await res.text()).trim() || res.statusText);
    return res.json();
  };

  const run = async (button, status) => {
    const kind = button.dataset.passkey;
    if (!window.PublicKeyCredential) throw new Error("This browser can't use passkeys.");
    const options = await post(button.dataset.begin);
    const publicKey = decode(kind, options.publicKey);
    const cred = await navigator.credentials[kind]({ publicKey });
    if (!cred) throw new Error("No passkey was chosen.");
    status.textContent = "Checking…";
    const done = await post(button.dataset.finish, encode(cred));
    window.location.assign(done.redirect || "/");
  };

  document.addEventListener("DOMContentLoaded", () => {
    const status = document.querySelector("[data-status]");
    for (const button of document.querySelectorAll("button[data-passkey]")) {
      button.addEventListener("click", async () => {
        button.disabled = true;
        status.textContent = "";
        try {
          await run(button, status);
        } catch (err) {
          status.textContent = err.name === "NotAllowedError" ? "Cancelled, or that took too long. Try again." : err.message;
          button.disabled = false;
        }
      });
    }
  });
})();
