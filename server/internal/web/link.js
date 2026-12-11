// Phone link page. The token lives in the URL fragment, which the browser never
// sends to the server; opening or prefetching the page changes nothing. Only
// the button posts it.

import { loadI18n, t } from "/v/assets/js/i18n.js";

async function post(path, body) {
  const res = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
    credentials: "same-origin",
  });
  let data = null;
  try { data = await res.json(); } catch { /* empty body */ }
  return { status: res.status, data };
}

async function main() {
  await loadI18n();
  const status = document.getElementById("status");
  const form = document.getElementById("form");
  const token = decodeURIComponent(location.hash.replace(/^#/, ""));
  if (location.hash) history.replaceState(null, "", location.pathname);

  const fail = (key) => {
    status.textContent = t(key);
    status.classList.add("error");
    status.classList.remove("muted");
    status.hidden = false;
  };
  if (!token) return fail("link.invalid");

  const peek = await post("/api/vps/link/peek", { token });
  if (peek.status !== 200) return fail(peek.status === 429 ? "link.tooMany" : "link.invalid");

  const childName = peek.data.childName;
  status.hidden = true;
  document.getElementById("ask").textContent = t("link.ask", { name: childName });
  document.getElementById("deviceName").value = peek.data.deviceName || "";
  form.hidden = false;

  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const go = document.getElementById("go");
    go.disabled = true;
    go.textContent = t("link.working");
    const out = await post("/api/vps/link/redeem", {
      token, deviceName: document.getElementById("deviceName").value,
    });
    if (out.status === 200) {
      form.hidden = true;
      status.hidden = false;
      status.classList.remove("error");
      status.textContent = out.data.status === "pending"
        ? t("link.pending") : t("link.done", { name: childName });
      if (out.data.status !== "pending") document.getElementById("next").hidden = false;
      return;
    }
    go.disabled = false;
    go.textContent = t("link.button");
    form.hidden = true;
    if (out.status === 409) return fail("link.deviceCap");
    if (out.status === 429) return fail("link.tooMany");
    return fail(out.status === 400 ? "link.invalid" : "link.failed");
  });
}

main();
