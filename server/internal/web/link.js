// Phone link page. The token lives in the URL fragment, which the browser never
// sends to the server; opening or prefetching the page changes nothing. Only
// the button posts it. (A phone's camera app opens this page in its own in-app
// browser, so the unlinked page can also scan the QR from inside the real one.)

import { loadI18n, t } from "/v/assets/js/i18n.js";
import { peek, redeem, REDIRECT_MS } from "/v/assets/js/linkflow.js";
import { installButtonAfterLink } from "/v/assets/js/unlinkedlayout.js";
import { captureInstallPrompt, isStandalone, isIOSDevice } from "/v/assets/chat/js/install.js";

const installer = captureInstallPrompt(window);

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

  const p = await peek({ token });
  if (!p.ok) return fail(p.key);

  const childName = p.childName;
  status.hidden = true;
  document.getElementById("ask").textContent = t("link.ask", { name: childName });
  document.getElementById("deviceName").value = p.deviceName;
  form.hidden = false;

  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const go = document.getElementById("go");
    go.disabled = true;
    go.textContent = t("link.working");
    const out = await redeem({ token }, document.getElementById("deviceName").value);
    if (out.ok) {
      if (out.pending) {
        // The status page asks the server what became of the request, and keeps asking.
        location.replace("/v/unlinked.html");
        return;
      }
      form.hidden = true;
      status.hidden = false;
      status.classList.remove("error");
      status.textContent = t("link.done", { name: childName });
      if (!out.pending) {
        document.getElementById("next").hidden = false;
        const btn = document.getElementById("installBtn");
        const env = { standalone: isStandalone(window), isIOS: isIOSDevice(navigator) };
        const offer = () => { btn.hidden = !installButtonAfterLink({ hasPrompt: installer.has(), ...env }); };
        offer();
        window.addEventListener("beforeinstallprompt", () => setTimeout(offer, 0));
        btn.addEventListener("click", async () => { await installer.prompt(); offer(); });
        setTimeout(() => location.replace("/"), installer.has() ? REDIRECT_MS * 4 : REDIRECT_MS);
      }
      return;
    }
    go.disabled = false;
    go.textContent = t("link.button");
    form.hidden = true;
    fail(out.key);
  });
}

main();
