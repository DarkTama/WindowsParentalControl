// The page the service worker shows when a navigation fails. Its text is
// switched with the same language choice as the app; it retries on its own.
const TEXT = {
  id: { h: 'Tidak ada koneksi', p: 'Pesan yang kamu tulis disimpan di HP dan terkirim sendiri saat koneksi kembali. Halaman ini membuka ulang aplikasi saat internet ada.', retry: 'Coba lagi' },
  en: { h: 'No connection', p: 'Messages you wrote are kept on this phone and are sent by themselves when the connection is back. This page reopens the app when the internet returns.', retry: 'Try again' },
};

function pick() {
  try {
    const saved = localStorage.getItem('pc.lang');
    if (saved === 'en' || saved === 'id') return saved;
  } catch {
    /* use the admin's preset */
  }
  const m = /(?:^|;\s*)pc_dl=(en|id)(?:;|$)/.exec(document.cookie || '');
  return m ? m[1] : 'id';
}

const lang = pick();
const s = TEXT[lang];
document.documentElement.lang = lang;
document.title = s.h;
document.getElementById('h').textContent = s.h;
document.getElementById('p').textContent = s.p;
document.getElementById('retry').textContent = s.retry;

const again = () => location.reload();
document.getElementById('retry').addEventListener('click', again);
window.addEventListener('online', again);
