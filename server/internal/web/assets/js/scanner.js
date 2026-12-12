// In-page QR scanner. The rear camera runs inside this page; frames are decoded here and never leave
// the phone. BarcodeDetector is used when the browser has it, else the bundled jsQR.
//
// startScan(video, onText) -> Promise<stop()>. Rejects with an Error whose .name is
//   'NotAllowedError' (camera refused), 'NotFoundError' (no camera) or 'NotSupportedError'.
// onText(text) is called for each decoded QR; return true to say "this is the one" and the camera stops.

const SCAN_EVERY_MS = 150;
const MAX_SIDE = 640;

function loadJsQR() {
  if (window.jsQR) return Promise.resolve(window.jsQR);
  return new Promise((resolve, reject) => {
    const s = document.createElement('script');
    s.src = '/v/assets/js/jsQR.min.js';
    s.onload = () => (window.jsQR ? resolve(window.jsQR) : reject(new Error('jsQR missing')));
    s.onerror = () => reject(new Error('jsQR failed to load'));
    document.head.append(s);
  });
}

async function makeDecoder() {
  if ('BarcodeDetector' in window) {
    try {
      const formats = await window.BarcodeDetector.getSupportedFormats();
      if (formats.includes('qr_code')) {
        const detector = new window.BarcodeDetector({ formats: ['qr_code'] });
        return async (video) => (await detector.detect(video)).map(b => b.rawValue);
      }
    } catch (e) { /* fall through to jsQR */ }
  }
  const jsQR = await loadJsQR();
  const canvas = document.createElement('canvas');
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  return async (video) => {
    const w = video.videoWidth, h = video.videoHeight;
    if (!w || !h) return [];
    const k = Math.min(1, MAX_SIDE / Math.max(w, h));
    canvas.width = Math.round(w * k);
    canvas.height = Math.round(h * k);
    ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
    const img = ctx.getImageData(0, 0, canvas.width, canvas.height);
    const hit = jsQR(img.data, img.width, img.height, { inversionAttempts: 'dontInvert' });
    return hit ? [hit.data] : [];
  };
}

export async function startScan(video, onText) {
  if (!navigator.mediaDevices?.getUserMedia) {
    const e = new Error('no camera API');
    e.name = 'NotSupportedError';
    throw e;
  }
  const decode = await makeDecoder();
  const stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' }, audio: false });
  let stopped = false;
  let timer = 0;
  const stop = () => {
    stopped = true;
    clearTimeout(timer);
    for (const track of stream.getTracks()) track.stop();
    video.srcObject = null;
  };
  video.setAttribute('playsinline', '');
  video.muted = true;
  video.srcObject = stream;
  try { await video.play(); } catch (e) { stop(); throw e; }

  let busy = false;
  const tick = async () => {
    if (stopped) return;
    if (!busy && video.readyState >= 2) {
      busy = true;
      try {
        for (const text of await decode(video)) {
          if (!stopped && onText(text) === true) { stop(); return; }
        }
      } catch (e) { /* a bad frame; the next one tries again */ }
      busy = false;
    }
    if (!stopped) timer = setTimeout(tick, SCAN_EVERY_MS);
  };
  tick();
  return stop;
}
