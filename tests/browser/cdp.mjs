// A small Chrome DevTools Protocol driver for a headless Edge or Chrome. Test tooling only.
// Each launch gets its own profile; the debugging port is chosen by the browser
// (--remote-debugging-port=0) and read back from DevToolsActivePort.
import { spawn } from 'node:child_process';
import { mkdtempSync, existsSync, readFileSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const CANDIDATES = [
  process.env.BROWSER_PATH,
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/microsoft-edge',
].filter(Boolean);

export function findBrowser() {
  return CANDIDATES.find((p) => existsSync(p)) || null;
}

export async function launch(name, { lang = 'id-ID', mobile = true } = {}) {
  const exe = findBrowser();
  if (!exe) throw new Error('no Edge or Chrome found (set BROWSER_PATH)');
  const dir = mkdtempSync(join(tmpdir(), 'pc-e2e-' + name + '-'));
  const proc = spawn(exe, [
    '--headless=new', '--remote-debugging-port=0', `--user-data-dir=${dir}`,
    '--ignore-certificate-errors', '--no-first-run', '--no-default-browser-check', `--lang=${lang}`,
    '--window-size=412,900', 'about:blank',
  ], { stdio: 'ignore' });
  let port = null;
  for (let i = 0; i < 150 && !port; i++) {
    const f = join(dir, 'DevToolsActivePort');
    if (existsSync(f)) port = readFileSync(f, 'utf8').split('\n')[0].trim() || null;
    if (!port) await sleep(100);
  }
  if (!port) throw new Error(name + ': the browser did not open a debugging port');
  let page = null;
  for (let i = 0; i < 100 && !page; i++) {
    try {
      page = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find((t) => t.type === 'page') || null;
    } catch { /* not up yet */ }
    if (!page) await sleep(100);
  }
  if (!page) throw new Error(name + ': no page target');
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.addEventListener('open', r, { once: true }); ws.addEventListener('error', j, { once: true }); });
  let id = 0;
  const wait = new Map();
  const events = [];
  ws.addEventListener('message', (e) => {
    const m = JSON.parse(e.data);
    if (m.id && wait.has(m.id)) { wait.get(m.id)(m); wait.delete(m.id); } else if (m.method) events.push(m);
  });
  const send = (method, params = {}) => new Promise((r) => { const i = ++id; wait.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
  await send('Network.enable'); await send('Runtime.enable'); await send('Page.enable'); await send('Log.enable');
  if (mobile) await send('Emulation.setDeviceMetricsOverride', { width: 412, height: 900, deviceScaleFactor: 2, mobile: true });
  // A headless page can report itself hidden, and the app only polls while visible.
  await send('Emulation.setFocusEmulationEnabled', { enabled: true });
  const evalJs = async (expr) => {
    const r = await send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.result?.exceptionDetails) throw new Error(name + ': ' + (r.result.exceptionDetails.exception?.description || r.result.exceptionDetails.text));
    return r.result?.result?.value;
  };
  return {
    name, send, evalJs, events,
    cookie: (origin, cname, value) => send('Network.setCookie', { url: origin, name: cname, value, secure: true, httpOnly: true, path: '/', sameSite: 'Strict' }),
    async goto(url, ms = 2500) { await send('Page.navigate', { url }); await sleep(ms); },
    // Polls fn() (a page expression) until it returns truthy or the time is up; returns the last value.
    async until(expr, ms = 10000, step = 250) {
      let v;
      for (let t = 0; t < ms; t += step) {
        try { v = await evalJs(expr); } catch { v = undefined; }
        if (v) return v;
        await sleep(step);
      }
      return v;
    },
    mark() { return events.length; },
    since(mark, method) { return events.slice(mark).filter((e) => e.method === method); },
    // Uncaught exceptions and console/CSP errors, minus expected network refusals.
    problems(mark = 0) {
      return events.slice(mark).flatMap((e) => {
        if (e.method === 'Runtime.exceptionThrown') {
          const d = e.params.exceptionDetails;
          const msg = d.exception?.description || d.text || '';
          // Edge's own components message their extension pages; that is not the app.
          if (/Receiving end does not exist/.test(msg)) return [];
          return ['exception: ' + msg];
        }
        if (e.method === 'Log.entryAdded' && e.params.entry.level === 'error') {
          const txt = e.params.entry.text + ' ' + (e.params.entry.url || '');
          if (/Failed to load resource/.test(txt)) return []; // refusals the test provokes (403, 404, 429)
          return ['log: ' + txt];
        }
        return [];
      });
    },
    async shot(path) { const r = await send('Page.captureScreenshot', { format: 'png' }); writeFileSync(path, Buffer.from(r.result.data, 'base64')); },
    close() { try { ws.close(); } catch { /* gone */ } proc.kill(); setTimeout(() => { try { rmSync(dir, { recursive: true, force: true }); } catch { /* locked */ } }, 1500); },
  };
}
