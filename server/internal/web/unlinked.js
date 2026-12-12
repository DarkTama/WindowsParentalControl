// The page a phone lands on when it is not linked. It links itself, in this browser:
// scan the PC's QR with the camera inside the page, or type the 6-digit code.
// The cookie that results belongs to this browser, which is the point.

import { loadI18n, t } from "/v/assets/js/i18n.js";
import { parseLinkText, codeDigits } from "/v/assets/js/linkcore.js";
import { peek, redeem, REDIRECT_MS } from "/v/assets/js/linkflow.js";
import { startScan } from "/v/assets/js/scanner.js";
import { unlinkedLayout, installButtonAfterLink } from "/v/assets/js/unlinkedlayout.js";
import { captureInstallPrompt, isStandalone, isIOSDevice } from "/v/assets/chat/js/install.js";

await loadI18n();

const $ = (id) => document.getElementById(id);
const status = $("status");
const views = ["choose", "scanner", "codeForm", "form", "done"];
let stopScan = null;
let cred = null;      // { token } or { code } once peek said yes
let childName = "";
const installer = captureInstallPrompt(window);
const env = { standalone: isStandalone(window), isIOS: isIOSDevice(navigator) };

const layout = unlinkedLayout(env);

function show(name) {
  // An iPhone Safari tab only shows the install steps (see unlinkedlayout.js).
  if (!layout.controls && name !== "done") name = null;
  for (const v of views) $(v).hidden = v !== name;
  $("iosSteps").hidden = !layout.iosSteps || name === "done";
  $("note").hidden = name === "done" || !layout.controls;
}

function say(text, isError) {
  status.textContent = text;
  status.hidden = !text;
  status.classList.toggle("error", !!isError);
  status.classList.toggle("muted", !isError);
}

function endScan() {
  if (stopScan) { stopScan(); stopScan = null; }
}

// Camera not usable: say so in one line and put the cursor in the code field.
function fallbackToCode(key) {
  endScan();
  show("codeForm");
  say(t(key), false);
  $("code").focus();
}

async function begin(c) {
  say(t("link.loading"), false);
  const p = await peek(c);
  if (!p.ok) {
    cred = null;
    show("choose");
    say(t(p.key), true);
    return;
  }
  cred = c;
  childName = p.childName;
  say("", false);
  $("ask").textContent = t("link.ask", { name: childName });
  $("deviceName").value = p.deviceName;
  show("form");
}

$("scanBtn").addEventListener("click", async () => {
  say("", false);
  show("scanner");
  try {
    stopScan = await startScan($("video"), (text) => {
      const token = parseLinkText(text, location.origin);
      if (!token) { say(t("unlinked.notOurs"), true); return false; }
      // The camera is off from here on; peek runs on the token alone.
      queueMicrotask(() => { stopScan = null; begin({ token }); });
      return true;
    });
  } catch (e) {
    fallbackToCode(e && e.name === "NotAllowedError" ? "unlinked.camDenied"
      : e && e.name === "NotFoundError" ? "unlinked.camNone" : "unlinked.camUnsupported");
  }
});

$("cancelScan").addEventListener("click", () => {
  endScan();
  say("", false);
  show("choose");
});

$("codeBtn").addEventListener("click", () => {
  say("", false);
  show("codeForm");
  $("code").focus();
});

$("codeForm").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const code = codeDigits($("code").value);
  if (!code) { say(t("link.invalid"), true); $("code").focus(); return; }
  $("codeGo").disabled = true;
  await begin({ code });
  $("codeGo").disabled = false;
});

$("form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const go = $("go");
  go.disabled = true;
  go.textContent = t("link.working");
  const out = await redeem(cred, $("deviceName").value);
  go.disabled = false;
  go.textContent = t("link.button");
  if (!out.ok) {
    cred = null;
    show("choose");
    say(t(out.key), true);
    return;
  }
  show("done");
  say(out.pending ? t("link.pending") : t("link.done", { name: childName }), false);
  $("nextLink").parentElement.hidden = out.pending;
  if (!out.pending) {
    // The install button needs the browser's prompt, which may arrive late: look now and once more.
    const offer = () => { $("installBtn").hidden = !installButtonAfterLink({ hasPrompt: installer.has(), ...env }); };
    offer();
    window.addEventListener("beforeinstallprompt", () => setTimeout(offer, 0));
    $("installBtn").addEventListener("click", async () => { await installer.prompt(); offer(); });
    setTimeout(() => location.replace("/"), installer.has() ? REDIRECT_MS * 4 : REDIRECT_MS);
  }
});

window.addEventListener("pagehide", endScan);
document.addEventListener("visibilitychange", () => { if (document.hidden) endScan(); });

show("choose");
say("", false);
