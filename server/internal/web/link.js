// Phone link page. The token lives in the URL fragment, which the browser never
// sends to the server; opening or prefetching the page changes nothing. Only
// the button posts it.

export async function loadStrings() {
  const lang = (navigator.language || "id").toLowerCase().startsWith("en") ? "en" : "id";
  const res = await fetch("/v/link.i18n.json", { cache: "no-store" });
  const all = await res.json();
  return all[lang] || all.id;
}

export function applyStrings(strings) {
  for (const el of document.querySelectorAll("[data-i18n]")) {
    const text = strings[el.dataset.i18n];
    if (text) el.textContent = text;
  }
}

function fill(text, name) {
  return text.replace("{name}", name);
}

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
  const strings = await loadStrings();
  applyStrings(strings);
  const status = document.getElementById("status");
  const form = document.getElementById("form");
  const token = decodeURIComponent(location.hash.replace(/^#/, ""));
  if (location.hash) history.replaceState(null, "", location.pathname);

  const fail = (key) => {
    status.textContent = strings[key];
    status.classList.add("error");
    status.classList.remove("muted");
    status.hidden = false;
  };
  if (!token) return fail("link.invalid");

  const peek = await post("/api/vps/link/peek", { token });
  if (peek.status !== 200) return fail(peek.status === 429 ? "link.tooMany" : "link.invalid");

  const childName = peek.data.childName;
  status.hidden = true;
  document.getElementById("ask").textContent = fill(strings["link.ask"], childName);
  document.getElementById("deviceName").value = peek.data.deviceName || "";
  form.hidden = false;

  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const go = document.getElementById("go");
    go.disabled = true;
    go.textContent = strings["link.working"];
    const out = await post("/api/vps/link/redeem", {
      token, deviceName: document.getElementById("deviceName").value,
    });
    if (out.status === 200) {
      form.hidden = true;
      status.hidden = false;
      status.classList.remove("error");
      status.textContent = out.data.status === "pending"
        ? strings["link.pending"] : fill(strings["link.done"], childName);
      if (out.data.status !== "pending") document.getElementById("next").hidden = false;
      return;
    }
    go.disabled = false;
    go.textContent = strings["link.button"];
    form.hidden = true;
    if (out.status === 409) return fail("link.deviceCap");
    if (out.status === 429) return fail("link.tooMany");
    return fail(out.status === 400 ? "link.invalid" : "link.failed");
  });
}

if (!new URL(import.meta.url).searchParams.has("lib")) main();
