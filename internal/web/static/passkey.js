(function () {
  "use strict";
  var loc = function (s) { var a = arguments; return String((globalThis.TP_I18N || {})[s] ?? s).replace(/\{(\d+)\}/g, function (m, i) { return +i + 1 < a.length ? a[+i + 1] : m; }); };
  var supported = !!(window.PublicKeyCredential && navigator.credentials);

  function bytes(text) {
    return Uint8Array.from(atob(text.replace(/-/g, "+").replace(/_/g, "/")), function (c) { return c.charCodeAt(0); });
  }

  function text(buffer) {
    return btoa(Array.from(new Uint8Array(buffer), function (b) { return String.fromCharCode(b); }).join("")).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  async function create(options) {
    options.challenge = bytes(options.challenge);
    options.user.id = bytes(options.user.id);
    (options.excludeCredentials || []).forEach(function (c) { c.id = bytes(c.id); });
    var made = await navigator.credentials.create({ publicKey: options });
    return pack(made, {
      attestationObject: text(made.response.attestationObject),
      transports: made.response.getTransports ? made.response.getTransports() : [],
    });
  }

  async function get(options) {
    options.challenge = bytes(options.challenge);
    var got = await navigator.credentials.get({ publicKey: options });
    return pack(got, {
      authenticatorData: text(got.response.authenticatorData),
      signature: text(got.response.signature),
      userHandle: got.response.userHandle ? text(got.response.userHandle) : "",
    });
  }

  function pack(credential, response) {
    response.clientDataJSON = text(credential.response.clientDataJSON);
    return JSON.stringify({ id: credential.id, rawId: text(credential.rawId), type: credential.type, response: response });
  }

  function explain(err) {
    if (err.name === "InvalidStateError") return loc("Thiết bị này đã có passkey cho tài khoản của bạn.");
    if (err.name === "NotAllowedError" || err.name === "AbortError") return loc("Đã huỷ hoặc hết thời gian chờ passkey. Hãy thử lại.");
    if (err.name === "TypeError") return loc("Lỗi mạng, hãy thử lại");
    return err.shown || loc("Không dùng được passkey trên trình duyệt này.");
  }

  async function options(form) {
    var res = await fetch(form.dataset.passkeyBegin, {
      method: "POST", body: new URLSearchParams(new FormData(form)), headers: { "X-Requested-With": "fetch" }, cache: "no-store",
    });
    if (res.status === 401) {
      window.location.assign("/login?next=" + encodeURIComponent(window.location.pathname));
    }
    if (!res.ok) throw Object.assign(new Error("begin"), { shown: (await res.text()).trim() });
    return (await res.json()).publicKey;
  }

  function wire(form, ask) {
    var button = form.querySelector("button"), problem = form.querySelector("[data-passkey-problem]");
    form.hidden = !supported;
    form.addEventListener("submit", async function (e) {
      e.preventDefault();
      if (button.disabled) return;
      button.disabled = true;
      problem.hidden = true;
      try {
        form.elements.credential.value = await ask(await options(form));
        form.submit();
      } catch (err) {
        problem.textContent = explain(err);
        problem.hidden = false;
        button.disabled = false;
      }
    });
    window.addEventListener("pageshow", function (e) {
      if (!e.persisted) return;
      form.elements.credential.value = "";
      button.disabled = false;
    });
  }

  document.querySelectorAll("[data-passkey-login]").forEach(function (f) { wire(f, get); });
  document.querySelectorAll("[data-passkey-add]").forEach(function (f) { wire(f, create); });
  document.querySelectorAll("[data-passkey-unsupported]").forEach(function (p) { p.hidden = supported; });
})();
