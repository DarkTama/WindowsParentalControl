# Handoff: Parental Control v2, status project 2 (UI redesign)

Tanggal: 2026-12-10, diperbarui 2026-12-11 (fase 2b, 2c, dan project 3 selesai dikerjakan)

Dokumen ini untuk siapa pun (orang atau agent) yang melanjutkan pekerjaan tanpa konteks percakapan sebelumnya.

## 1. Mulai dari sini

1. Baca roadmap (sumber kebenaran, 5 project). Keputusan project tercatat di sana.
2. Baca spec project 2 dan plan fase 2a, 2b, 2c.
3. Yang tersisa untuk project 2 dan 3 adalah cek manual oleh pengguna: bagian "Fase 2c — cek manual" dan "Project 3 — cek manual".
4. Jangan tanya ulang soal scope sebelum membaca roadmap dan plan.

## 2. Tautan penting

| Dokumen | Lokasi |
|---|---|
| Roadmap Parental Control v2 (Claude Doc, sumber kebenaran) | https://claude.ai/artifact/4L39i9hG1YP3ViMg36GVD9 |
| Mockup UI (kanvas Ink & Gold, 10 board) | https://claude.ai/artifact/J9n8A5d1gU1P1n8MUxLPH7 |
| Spec project 2 | `docs/superpowers/specs/2026-12-10-project2-ui-redesign-design.md` |
| Plan fase 2a | `docs/superpowers/plans/2026-12-10-project2a-foundation.md` |
| Plan fase 2b | `docs/superpowers/plans/2026-12-11-project2b-web-admin.md` |
| Plan fase 2c | `docs/superpowers/plans/2026-12-11-project2c-wpf-agent.md` |
| Spec project 3 | `docs/superpowers/specs/2026-12-11-project3-flows-turns-design.md` |
| Plan project 3 | `docs/superpowers/plans/2026-12-11-project3-flows-turns.md` |
| Spec project 4 | `docs/superpowers/specs/2026-12-12-project4-vps-passkeys-design.md` |
| Plan project 4 | `docs/superpowers/plans/2026-12-12-project4-vps-passkeys.md` |
| Spec project 5 | `docs/superpowers/specs/2026-12-12-project5-family-chat-design.md` |
| Plan project 5 | `docs/superpowers/plans/2026-12-12-project5-family-chat.md` |
| Panduan pasang VPS (Indonesia, pemula; chat di bagian D.13) | `server/deploy/README.md` |
| Spec project 1 | `docs/superpowers/specs/2026-12-10-project1-fork-fixes-design.md` |
| Plan project 1 | `docs/superpowers/plans/2026-12-10-project1-fork-fixes.md` |

## 3. Status project

| No | Project | Status | Catatan |
|---|---|---|---|
| 1 | Fork fixes | Kode selesai, sudah di-push ke `main` pada `8a0cfdf` | Lihat item terbuka di bawah |
| 2 | UI redesign | Fase 2a, 2b, 2c selesai dikodekan di branch lokal (belum di-push, belum di-merge ke `main`) | Cek manual pengguna belum dilakukan |
| 3 | Pengecualian jadwal, giliran, aplikasi yang sering dipakai | Selesai dikodekan di branch lokal `feat/project3-flows-turns` (belum di-push, belum di-merge ke `main`) | Cek manual pengguna belum dilakukan: bagian "Project 3 — cek manual" |
| 4 | VPS, passkey, hubungkan HP anak, antrean offline | Selesai dikodekan di branch lokal `feat/project4-vps-passkeys` (belum di-push, belum di-merge ke `main`). Gate lulus, termasuk tes end-to-end dengan server Go asli di PC ini | Cek manual pengguna belum dilakukan: bagian "Project 4 — cek manual" (butuh VPS, domain, dan ponsel asli) |
| 5 | Obrolan keluarga, hubungkan HP wajib, PWA | Selesai dikodekan di branch `feat/project5-family-chat` (belum di-push, belum di-merge ke `main`). Gate lulus, termasuk tes end-to-end project 5 dengan server Go asli di PC ini (`tests/ParentalControl.Tests/Phase5/EndToEndChecks.cs`) dan guard `Phase5/GuardChecks5.cs` | Cek manual pengguna belum dilakukan: bagian "Project 5 — cek manual" (butuh VPS di Dokploy, dua ponsel Android, akun Windows anak, bot Telegram, idealnya iPhone) |

### Item terbuka project 1

- [ ] Tes manual di plan Task 3 Step 5: beri +30 menit dekat akhir jendela, sesi harus tetap tidak terkunci. Lalu −15 menit, akhir jendela harus kembali bergeser.
- [ ] Cek manual aplikasi Admin dari Task 5 (admin dikenali lewat SID).
- [ ] Belum ada rilis. `AppVersion` masih 1.5.0, dan tag terakhir adalah v1.5.0.

## 4. Fase 2a: yang sudah dikerjakan

Branch: `feat/project2a-foundation`, dasar dari `main` `8a0cfdf`.

### Commit (urut dari yang paling lama)

| SHA | Isi |
|---|---|
| `81e12ca` | docs: spec dan plan |
| `2f647ae` | T1: token, base styles, tema |
| `fb5f5b8` | T2: wwwroot embedded di bawah /assets |
| `894ea57` | merge T3: kamus ID/EN |
| `3d79437` | T4: halaman login statis |
| `195cb3b` | T6: portal anak + `GET /api/request/state` |
| `77a1442` | merge T5: dashboard admin ke wwwroot |
| `5dafafa` | fix: using yang sudah usang |

### Hasil

- `AdminPage.cs` (1.506 baris) dan `RequestPage.cs` (953 baris) sudah dihapus.
- Halaman sekarang ada di `src/ParentalControl.Service/wwwroot/` (folder `admin/`, `request/`, `css/`, `js/`, `i18n/`).
- File wwwroot di-embed lewat `ManifestEmbeddedFileProvider` (paket `Microsoft.Extensions.FileProviders.Embedded` 8.0.34).
- Layout dan perilaku dipindahkan 1:1. Redesign visual ada di fase 2b.
- `ResolveRequestUser` ada di `src/ParentalControl.Service/Web/RequestState.cs`. Fungsi ini juga mengembalikan `IsAdminTesting`.

### Tes baru di `tests/ParentalControl.Tests/Program.cs`

- Kontras WCAG ≥ 4.5 di kedua tema.
- CSS terlarang: gradient, backdrop-filter, drop-shadow, transition all.
- Tidak ada teks redup di atas permukaan yang terangkat.
- Setiap link `/assets` harus ada filenya.
- Paritas key ID/EN.
- Kata grace, bonus, dan extension tidak boleh muncul di file i18n.

### Gate pada branch hasil merge

- `dotnet build ParentalControl.slnx -c Debug`: 0 error.
- `dotnet run --project tests/ParentalControl.Tests -c Debug`: berakhir dengan `ALL ASSERTIONS PASSED`.

### Perubahan perilaku (ditemukan worker)

- Teks yang ditulis anak sekarang di-escape sebagai HTML.
- Login gagal redirect ke `/admin?error=1`.
- Handler `/admin` mengisi `__APP_VERSION__` ke index.html.
- Mode EN: portal menampilkan pesan generik untuk error `POST /api/request`, karena API hanya membalas dalam bahasa Indonesia.

## 5. Sign-off fase 2a

Catatan 2026-12-11: worker sudah mengecek halaman di instance terpisah (`ac7155c`). Tampilan web sudah diganti di fase 2b, jadi daftar di 5.1 berlaku sebagai cek fungsi. Push dan PR di 5.3 belum dilakukan.

### 5.1 Klik-through manual dengan service asli

Port 5050 dipakai service yang terpasang. Worker hanya mengecek di host terpisah, jadi pengecekan ini belum pernah dilakukan dengan service asli.

Langkah:

1. Hentikan service yang terpasang. Di PowerShell admin: `Stop-Service <nama service>`. Nama service ada di installer.
2. Jalankan service dari branch ini dalam mode console.
3. Cek pada lebar 390 px (ponsel) dan desktop, di kedua tema dan kedua bahasa.

Daftar cek:

- [ ] Login: kode salah → error; kode benar → dashboard; cookie lama setelah restart → kembali ke login.
- [ ] Tambah waktu dan ambil waktu.
- [ ] Setujui atau tolak permintaan.
- [ ] Kunci dengan delay 15 detik, dan force logoff.
- [ ] Kirim pesan.
- [ ] Capture, mode watch, kirim capture ke Telegram.
- [ ] Edit jadwal, tambah/hapus pengecualian, preset.
- [ ] Preset tanggal aktivitas.
- [ ] Pengaturan notifikasi.
- [ ] Cek pembaruan.
- [ ] Stop service saat halaman terbuka → muncul error, bukan halaman kosong.
- [ ] Portal anak: countdown berjalan; user konsol tanpa batasan → tetap di portal, tidak redirect (diubah di project 3, lihat P1–P4); `?user=` berfungsi; permintaan pending; batas harian tercapai; offline.
- [ ] Storage diblokir (private window) → halaman tetap tampil.

### 5.2 Istilah yang perlu dikonfirmasi

| Istilah sekarang | Usulan |
|---|---|
| "Logoff" | Tetap dalam bahasa Indonesia |
| Curfew | Jam Batas |
| Telemetry | Pelacakan aktivitas |
| Kolom "Req" | Menit |

### 5.3 Setelah sign-off

- [ ] Push `feat/project2a-foundation`.
- [ ] Buka PR ke `main`.
- [ ] Merge.

## 6. Fase 2b dan 2c

Branch berantai: `feat/project2a-foundation` → `feat/project2b-web-admin` → `feat/project2c-wpf-agent`. Semuanya masih lokal.

| Fase | Isi | Status |
|---|---|---|
| 2b, web admin | 4 tab (Beranda, Jadwal, Aktivitas, Pengaturan), tampilan layar, bottom sheet, komponen di `js/components/`, halaman login baru, API tambahan (delay kunci, keputusan permintaan, status per anak, pengaturan yang dipindah dari WPF) | Selesai. Diperiksa worker di host terpisah. Belum dicek di ponsel asli, sesi anak asli, kunci asli, dan Telegram asli |
| 2c, WPF dan agent | Wizard 4 langkah + halaman status, token/string/kontrol bersama di `src/Shared/`, tema dan bahasa di widget dan dialog, pesan anak diedit di web, daftar semua kejadian di Aktivitas, aturan firewall di installer, guard di `tests/ParentalControl.Tests/Phase2c/` | Selesai. Gate lulus (build, tes, UI smoke). Aplikasi asli dan installer belum pernah dijalankan |

`DashboardView`, `UserDetailView`, `SettingsView`, dan paket MaterialDesign sudah dihapus.

### Keputusan tambahan fase 2c (2026-12-11)

- Popup Windows asli (kunci, peringatan waktu, jatah habis, login ditolak) tetap seperti sekarang. Judul, banner logon, dan hitung mundur kunci mengikuti bahasa anak.
- Menambah atau menghapus anak hanya lewat wizard WPF.
- Kode masuk (TOTP) wajib untuk menyelesaikan wizard. Di langkah 3, kartunya sekarang berada di atas Telegram.
- Firewall: TCP 5050, profil Private saja.

### Batasan yang diketahui

- Aturan firewall hanya untuk port 5050. Kalau `PARENTAL_CONTROL_WEB_PORT` dipakai, buat aturan sendiri.
- Masih satu bahasa: pesan Telegram untuk orang tua selain alur pilih alasan tolak, teks status agent "Akun tidak dibatasi", error API di halaman permintaan, dan detail kejadian yang tersimpan.
- `AppVersion` masih 1.5.0. Belum ada rilis.

## Fase 2c — cek manual

Build lalu pasang di PC uji (`build.ps1`), atau jalankan service dalam mode console setelah service terpasang dihentikan. Pakai akun anak uji. Untuk database kosong tanpa menyentuh data asli, set `PARENTAL_CONTROL_DATA_DIR` ke folder baru sebelum menjalankan service dan aplikasi setup.

### Installer dan firewall

- [ ] I1. Setelah instal, aturan "Parental Control Web" ada: inbound, TCP 5050, profil Private saja (`netsh advfirewall firewall show rule name="Parental Control Web" verbose`).
- [ ] I2. Instal ulang atau upgrade: aturan tetap satu, tidak dobel.
- [ ] I3. Jaringan berprofil Private: ponsel bisa membuka dashboard. Profil Public: tidak bisa (memang disengaja).
- [ ] I4. Uninstall: aturan hilang.

### Aplikasi setup (jalankan sebagai administrator)

- [ ] W1. Database baru: wizard terbuka; pilih bahasa; akun anak tampil; akun administrator nonaktif.
- [ ] W2. Langkah 2: `1700` dan `17:00` diterima; jam salah ditolak; "Akhir pekan lebih lama" memberi 240 menit Sabtu dan Minggu di jadwal web.
- [ ] W3. Tutup aplikasi di langkah 1 atau 2, buka lagi: batas dan jadwal tidak berubah. Pilihan bahasa di first run memang sudah tersimpan saat diklik.
- [ ] W4. Langkah 3: kartu kode masuk terlihat tanpa scroll; Deteksi ID dan Kirim pesan tes berhasil dengan bot asli; Lanjut nonaktif sampai kode authenticator yang benar dimasukkan.
- [ ] W5. "Jalankan setup lagi": jadwal dan pengecualian lama tetap; menghapus centang anak minta konfirmasi dulu, dan "No" tidak mengubah apa pun.
- [ ] W6. Halaman status: hentikan service → "berhenti" dan petunjuknya muncul dalam 5 detik; nyalakan → "berjalan".
- [ ] W7. Pindai QR dengan ponsel di Wi-Fi yang sama: halaman login terbuka (kalau tidak, cek I1 dan profil jaringan).
- [ ] W8. Salin dan "Buka dashboard web" berfungsi, dan browser tidak berjalan sebagai administrator.
- [ ] W9. "Buat kunci baru" lalu Batal: kode lama masih bisa masuk. Selesaikan kunci baru: hanya kode baru yang berlaku. "Matikan" minta konfirmasi.
- [ ] W10. Ganti Windows terang/gelap: aplikasi dan title bar mengikuti; chip Terang dan Gelap menimpanya dan bertahan setelah restart. Dengan "Animation effects" mati tidak ada fade atau skala. Tab mencapai semua kontrol.
- [ ] W11. Tab di langkah 1 dan 2: fokus emas terlihat; mengklik preset yang sudah terpilih tetap terpilih.
- [ ] W12. Pindah langkah ada fade singkat; dengan "Animation effects" mati tidak ada.
- [ ] W13. Buat akun Windows baru, tekan "Muat ulang" di langkah 1: akun muncul dan centang lain tidak hilang.
- [ ] W14. Telegram di halaman status: Deteksi ID, Kirim pesan tes, dan Simpan dengan bot asli.

### PC anak

- [ ] A1. Widget dalam keadaan normal, hampir habis (≤ 15 menit), menit terakhir (berdenyut), dan terkunci.
- [ ] A2. Pil mini; posisi geser diingat; game layar penuh memindahkan dan memudarkannya seperti sebelumnya. Cek juga pada skala tampilan 125% atau 150%: widget tetap di dalam layar.
- [ ] A3. Ganti bahasa anak di web: widget dan menu tray berubah dalam sekitar 10 detik, termasuk saat widget terkunci atau mini.
- [ ] A4. Ganti tema Windows saat widget hampir habis, terkunci, atau mini: warna berubah, keadaan tetap.
- [ ] A5. Tolak permintaan: toast menampilkan alasan.
- [ ] A6. "Animation effects" mati: tidak ada denyut.
- [ ] A7. Kirim pesan biasa dan mendesak ke dua monitor; jawab ya, tidak dengan chip, dan biarkan satu habis waktu.
- [ ] A8. Pengaturan widget: coba posisi, simpan, slider transparansi bisa digeser dengan mouse dan keyboard, dan pilihan tema bertahan setelah sign-out.
- [ ] A9. Kunci dengan peringatan 15 detik dan tunggu peringatan sisa waktu: popup Windows tetap muncul.
- [ ] A10. Widget mini di tepi kanan layar (termasuk saat game layar penuh), lalu tolak permintaan: toast utuh di dalam layar, pil tidak bergeser. Setelah toast hilang, posisi kembali seperti semula.

### Web dan Telegram

- [ ] B1. Edit "Sebelum layar dikunci", lalu kunci layar anak dengan peringatan 15 detik: teks baru, judul, dan baris hitung mundur dalam bahasa anak.
- [ ] B2. Ganti bahasa anak lalu langsung edit sebuah pesan: editor menampilkan teks bahasa baru.
- [ ] B3. Bahasa anak English, anak sign in: banner logon dalam bahasa Inggris.
- [ ] B4. Setujui dan tolak permintaan dari web dan dari Telegram: judul dan teks popup dalam bahasa anak.
- [ ] B5. Tolak dari Telegram dengan alasan preset, sekali dengan bahasa anak Indonesia dan sekali English: tombol dan alasan yang diterima anak mengikuti bahasa, sama dengan preset di web.
- [ ] B6. Aktivitas di ponsel: pilih hari yang lalu, cek daftar kejadian dan "Muat lebih banyak".

## Project 3 — cek manual

Status: semua task (1–9) selesai dikodekan. Gate lulus (build, self-check, UI smoke, sintaks JS, paritas i18n). Yang **belum pernah** dijalankan: `Win+L`, kunci, unlock, dan sign-in asli (jalur tahan saat sign-in belum dieksekusi sama sekali), popup Windows di layar, popup giliran di atas game layar penuh, Telegram asli, ponsel asli, dan pergantian hari.

Butuh PC uji dengan dua akun anak standar (di sini K = Kakak, A = Adik), ponsel di Wi-Fi yang sama, dan bot Telegram. Pasang di PC uji, atau jalankan service dalam mode console dengan `PARENTAL_CONTROL_DATA_DIR` ke folder baru setelah service terpasang dihentikan.

### Status kunci layar

- [ ] L1. Sebagai K (anak dengan batas), catat menit terpakai di Beranda web, tekan `Win+L`, biarkan di layar kunci (jangan ganti user), pantau dari ponsel 5 menit: K tampil terkunci dalam 60 detik dan tetap begitu, menit terpakai naik paling banyak 1. Di build `main` (pembanding "sebelum") K tampil dipakai lagi dalam 60 detik dan menit terus naik.
- [ ] L2. Buka kunci K dengan password: dalam 60 detik K tampil dipakai, menit naik lagi.
- [ ] L3. Ulangi L1 dengan "Switch user" sebagai pengganti `Win+L`: hasilnya sama.
- [ ] L4. K di layar `Win+L`, beri tambahan waktu dari web, buka kunci dalam 15 detik: catat apakah popup muncul di layar kunci, setelah dibuka, atau tidak sama sekali. Ulangi dengan permintaan yang ditolak dari Telegram.
- [ ] L5. K di layar `Win+L`, kirim pesan dari web dan satu lewat `/ask` (K ada di daftar `/ask`), buka kunci dalam 2 menit: dialog pesan ada dan jawabannya sampai ke orang tua. Kalau lebih lama, dilaporkan habis waktu.
- [ ] L6. K di layar `Win+L`, minta capture dari web dan dengan `/capture K`: keduanya bilang sesi terkunci atau tidak aktif.
- [ ] L7. Biarkan waktu K habis di layar `Win+L`, lalu buka kunci: K diberi tahu dan dikunci lagi.

Catatan (perilaku lama, bukan bug baru): setelah kunci karena waktu habis atau jam batas, popup setuju, tambah waktu, dan tolak tidak dikirim ke sesi itu.

### Giliran

- [ ] T1. Jendela jam keduanya sama. K sedang main. Di ponsel buka `/request`, pilih A, minta giliran: K mendapat popup tiga pilihan.
- [ ] T1c. Saat K mengetik atau menahan Spasi/Enter di game, A minta giliran: popup tidak terjawab sendiri.
- [ ] T1d. K di layar `Win+L` saat A minta; buka kunci dalam 5 menit: popup ada dengan sisa waktu jawab yang benar.
- [ ] T2. K memilih "5 menit lagi": widget menghitung mundur 5 menit, peringatan Windows muncul 1 menit sebelumnya, layar terkunci, A bisa sign in.
- [ ] T2b. Widget menempel di kanan bawah saat game layar penuh di monitor kedua: baris giliran tetap utuh di dalam layar.
- [ ] T3. Ulangi T2 dengan game layar penuh di satu monitor: apakah popup terlihat? Popup mengambil fokus saat muncul; catat apakah game layar penuh eksklusif ter-minimize.
- [ ] T4. Setelah terkunci, K pindah kembali dan memasukkan password: dikunci lagi dengan pesan "giliran A".
- [ ] T4b. Saat K ditahan, K sign out lalu sign in: K melihat pesan "giliran A" dan di-sign-out lagi.
- [ ] T5. K memilih "Nanti dulu": kartu muncul di Beranda web dan di Telegram. Setujui dari salah satu: yang lain bilang sudah diputuskan.
- [ ] T5b. Setelah disetujui di web, tekan "Tolak" di pesan Telegram lama: dibilang sudah diputuskan dan hitung mundur tetap jalan.
- [ ] T6. K mengabaikan popup 5 menit: naik ke orang tua. Tolak dengan alasan: ponsel A menampilkannya; minta lagi dalam 15 menit ditolak.
- [ ] T7. K 13:00–18:00, A 15:00–20:00, setelah 15:00: A minta, K hanya mendapat pemberitahuan 10 menit, tanpa pilihan menolak.
- [ ] T8. A memakai PC lalu sign out; setelah 10 menit K bisa sign in lagi. Juga: "Bolehkan masuk lagi" di web membolehkan K seketika.
- [ ] T9. Restart PC saat hitung mundur: setelah sign in, K tetap dikunci pada waktunya atau ditahan.
- [ ] T10. Tanpa internet, minta giliran: popup berfungsi; pesan Telegram sampai setelah tersambung lagi hanya kalau belum diputuskan.
- [ ] T10b. Offline, biarkan permintaan naik ke orang tua, putuskan di web, sambungkan lagi: tidak ada pesan Telegram yang datang.
- [ ] T11. Dari ponsel, tidak ada yang sign in: portal bilang PC sedang tidak dipakai.
- [ ] T12. Di ponsel asli: buka `/request`, pilih nama, kunci ponsel semenit, buka lagi: hitung mundur menyusul.

### Portal anak di ponsel

Diubah di task 9: `/request` tidak lagi redirect ke login admin.

- [ ] P1. Orang tua (akun admin) sign in di PC, ponsel anak membuka `/request` tanpa `?user=`: muncul pilihan "Saya:", bukan login admin. Setelah dipilih, tambah waktu dan minta giliran bisa dikirim atas nama anak itu.
- [ ] P2. Muat ulang halaman: nama yang dipilih diingat. Ganti nama lewat chip "Saya:": data dan permintaan mengikuti nama baru.
- [ ] P3. Anak A sedang di PC: dari ponsel K halaman menanyakan nama (bukan langsung A); dari "Request Screen Time" di tray A langsung halaman A.
- [ ] P4. Hanya satu akun anak: halaman langsung menampilkan anak itu tanpa pilihan.

### Jadwal dan aplikasi

- [ ] S1. "Hari ini sampai jam 21:00" menjelang akhir jendela K: K bisa memakai PC sampai 21:00.
- [ ] S1b. K sudah diberi tambahan waktu hari ini, lalu pakai "hari ini sampai jam…": K tetap bisa sampai jam yang dipilih.
- [ ] S2. "Besok libur" memberi besok jadwal hari Sabtu (sheet terbuka terisi, orang tua menekan Simpan). Rentang libur dua minggu tampil sebagai satu baris dan bisa dihapus sekaligus.
- [ ] S3. Ketuk tanggal di kalender pada ponsel, ubah, hapus. Editor dan portal anak default ke hari ini.
- [ ] S3b. Di ponsel asli, cek pemilih tanggal dan jam di ketiga sheet.
- [ ] S4. Catatan tabrakan muncul di editor dan hilang saat jamnya tidak lagi beririsan.
- [ ] S5. Aktivitas: daftar aplikasi cocok dengan yang benar-benar dipakai anak; urutan 7 dan 30 hari berbeda secara wajar; apakah nama proses cukup untuk tahu game mana yang harus di-uninstall?
- [ ] S6. Sisa 5 menit, tekan −15: toast dan kejadian menyebut 5.
- [ ] S7. Ganti portal ke English dan picu penolakan (batas harian): pesannya dalam bahasa Inggris.

### Batasan yang diketahui

- "Hari ini sampai jam…": kalau jatah hari ini sudah 0 karena potongan yang lebih besar dari batas, hasilnya bisa kurang. Untuk anak tanpa batas hari itu, preset ini membuat batas hari ini mulai 08:00.
- Rute lama pengecualian satu tanggal tidak berubah (error tanpa kode, menerima tanggal lampau).
- Pertanyaan giliran tidak punya popup Windows cadangan kalau agent tidak berjalan; 5 menit kemudian naik ke orang tua.
- `TurnEndpoints.cs` mengulang urutan penolakan `TurnService.Create` (termasuk angka jeda 15 menit): ubah keduanya sekaligus.

## Project 4 — cek manual

Status: semua task (1–13) selesai dikodekan. Gate lulus: Go (`build`, `vet`, `test -race`, build silang linux), .NET (build 0 error, tes berakhir `ALL ASSERTIONS PASSED`), UI smoke, sintaks JS, paritas i18n, tes node.

**Domain Anda:** `____________________` (tulis di sini; di semua perintah di bawah ganti `pc.example.com` dengan domain ini. Angka `203.0.113.10` hanya contoh alamat IP VPS).

### Yang sudah diuji otomatis di PC ini (tanpa service terpasang)

Tes `Phase4/EndToEndChecks.cs` membangun server Go, menjalankannya di `localhost` (TLS mode `dev`), memasangkan service dari build ini, lalu menjalankan semua alur lewat alamat VPS. Alat bantu `server/cmd/e2eclient` berperan sebagai HP orang tua (passkey virtual). Pernah dijalankan juga dengan service dalam mode console (`PARENTAL_CONTROL_DATA_DIR` ke folder sementara, `PARENTAL_CONTROL_WEB_PORT` ke port bebas, `PARENTAL_CONTROL_VPS_INSECURE=1`).

| Alur | Hasil |
|---|---|
| Pairing dengan kode dari `pcserver pair`, tunnel tersambung | Lulus (menemukan dan memperbaiki satu bug: jawaban pairing memakai `pc_id` dan `pc_secret`) |
| Tanpa identitas: halaman "belum terhubung"; `/api/agent/` tidak bisa dicapai dari VPS | Lulus |
| Daftar passkey dari tautan undangan, undangan kedua kali ditolak, login passkey | Lulus (passkey virtual) |
| Hubungkan HP anak (SID anak palsu): QR, peek, redeem, cookie perangkat, event `DEVICE_LINKED`, status Agent "linked", token yang sama tidak bisa dipakai lagi | Lulus |
| Portal tertaut: `/api/request/state` menjawab anak itu, `viaVps: true`, `?user=` saudara diabaikan, HP anak tidak bisa membuka `/api/admin/*` | Lulus (menemukan dan memperbaiki: `viaVps` belum dikirim) |
| Fasad admin lewat VPS: perangkat, passkey, status VPS, dashboard | Lulus |
| Tambah passkey kedua, hapus satu, passkey terakhir tidak bisa dihapus | Lulus (menghapus passkey mengeluarkan semua sesi admin, memang begitu rancangannya) |
| Cabut perangkat: permintaan berikutnya 401, PC diberi tahu (`DEVICE_REVOKED`) | Lulus |
| PC mati: portal anak "PC sedang mati", ajuan diantrekan, ajuan kedua ditolak, API admin 503, halaman `/v/offline.html` | Lulus |
| PC menyala lagi: ajuan masuk **sekali** sebagai permintaan untuk anak yang tertaut (bukan nama di isi pesan), antrean `applied` | Lulus (menemukan dan memperbaiki: jenis antrean `extension` ditolak PC sebagai tidak valid) |
| Proses server dimatikan paksa dan dijalankan lagi: tunnel tersambung sendiri, HP masih tertaut | Lulus (3 sampai 5 detik) |
| Server diam tanpa menutup koneksi: PC menyambung ulang sendiri | Lulus (ping aplikasi tiap 20 detik, mati setelah 45 detik; tes memakai waktu pendek) |
| Halaman Pengaturan (HP yang terhubung, Passkey) di service asli, lebar desktop, tema terang | Dilihat langsung, tampil benar |
| Kartu VPS di aplikasi WPF: belum terhubung, terhubung, tersambung, QR passkey, galat sempit | Dirender di UI smoke (dark dan light, ID dan EN) |

### Cek manual tambahan (perbaikan setelah uji VPS)

1. **Halaman PC mati pindah sendiri.** Matikan service, buka `/admin` lewat alamat VPS: muncul "PC sedang mati" dengan tombol Tema dan Bahasa. Nyalakan service lagi tanpa menyegarkan halaman: dalam sekitar 5 detik halaman pindah sendiri ke `/admin` (atau `/request` di HP yang tertaut).
2. **Langsung masuk setelah tambah passkey.** Buka tautan undangan passkey, buat passkey, lalu halaman langsung membuka `/admin` tanpa meminta masuk lagi. Centang "Ingat perangkat ini" untuk sesi 30 hari, tanpa centang 12 jam.
3. **Alamat jelas di jendela "Hubungkan HP" (Agent).** Di PC yang terhubung ke VPS, kalimat petunjuk menyebut domain VPS (tanpa `https://`) dengan huruf tebal. Di PC yang belum terhubung, yang tampil alamat LAN `http://<ip>:<port>`.

### Yang belum bisa diuji di PC ini

- Domain, DNS, sertifikat asli (autocert), Caddy atau nginx, firewall VPS, memori proses di VPS asli, backup pukul 03:10, salinan di luar VPS, `update.sh` di VPS.
- Passkey asli (sidik jari di ponsel, Windows Hello). Browser Orca tidak punya emulasi WebAuthn, jadi dipakai passkey virtual dari Go.
- QR dipindai dengan kamera ponsel asli; halaman tautan dan portal di ponsel asli (lebar 390 px, kunci layar, keyboard).
- Service terpasang, installer, ACL folder data, akun anak standar Windows asli (Agent, widget, popup tetap jalan), Telegram asli.
- Wi-Fi PC dimatikan beneran (hanya diuji dengan mematikan proses).

### E. Perbaikan dari uji ponsel asli (rute `/`, tautan di browser HP sendiri, kode 6 angka)

Belum diuji di ponsel asli; centang setelah versi baru ter-deploy dan PC tersambung.

- [ ] E1. Rute `/`: buka `https://pc.example.com/` di tiga keadaan: (a) HP yang belum tertaut → langsung ke `/v/unlinked.html` (bukan portal anak dan bukan "Gagal terhubung ke layanan parental control"); (b) HP anak yang sudah tertaut → `/request`; (c) browser yang masuk sebagai orang tua → `/admin`.
- [ ] E2. Orang tua tidak pernah melihat pilihan "Saya:" lewat VPS: saat masuk sebagai orang tua, buka `https://pc.example.com/request` → dialihkan ke `/admin`. `https://pc.example.com/api/request/state` menjawab 403 `admin_not_child`. Di jaringan rumah (`http://<ip-pc>:5050/request`) pilihan "Saya:" tetap muncul seperti biasa (itu pensiun di project 5).
- [ ] E3. Pindai QR dalam halaman, **Android Chrome**: di Agent, "Hubungkan HP". Di HP buka `https://pc.example.com/` → ketuk "Pindai QR dari PC", izinkan kamera, arahkan ke QR di layar PC. Kamera mati begitu QR terbaca; muncul "Hubungkan HP ini ke akun ...?"; ketuk Hubungkan → "HP terhubung ...", teks "Simpan halaman ini: ...", dan setelah sekitar 2 detik pindah ke `/request`. Agent di PC menampilkan "Terhubung: ...". Lalu buka `pc.example.com` di tab baru Chrome: langsung portal anak (kuki ada di Chrome ini).
- [ ] E4. Pindai QR dalam halaman, **iPhone Safari** (BarcodeDetector tidak ada di Safari, jadi ini memakai jsQR): sama seperti E3. Periksa: kamera belakang yang menyala, gambar tidak hitam, QR terbaca dalam beberapa detik, kamera mati setelahnya (titik hijau hilang).
- [ ] E5. Kamera ditolak: ketuk "Pindai QR dari PC", pilih Jangan izinkan → satu baris penjelasan dan kolom kode terisi fokus. QR lain (misalnya QR Wi-Fi atau alamat web lain) dipindai → "QR ini bukan kode Hubungkan HP dari PC", kamera tetap jalan.
- [ ] E6. Masukkan kode: Agent menampilkan kode 6 angka di bawah QR ("atau ketik kode ini di HP", contoh `123 456`). Di HP ketuk "Masukkan kode", ketik kode (dengan atau tanpa spasi) → sampai "Hubungkan HP ini ke akun ...?" lalu terhubung. Kode yang sudah dipakai, kedaluwarsa (lewat 2 menit), atau salah semuanya hanya "Kode kedaluwarsa, buat lagi di PC." Lima kode salah dari satu jaringan dalam 10 menit → "Terlalu banyak percobaan". Memakai QR menghanguskan kodenya, begitu pula sebaliknya.
- [ ] E7. Kamera aplikasi (QR dipindai lewat aplikasi kamera bawaan, browser dalam aplikasi): tautan masih berhasil, tetapi kuki ada di browser dalam aplikasi itu. Buka `pc.example.com` di Chrome → halaman "belum terhubung" dengan catatan "Kalau HP ini tadi sudah ditautkan lewat aplikasi kamera ..."; pindai lagi dari halaman ini → terhubung di Chrome.
- [ ] E8. Tautan "Saya orang tua, masuk" di halaman belum-terhubung membuka `/v/login.html`.
- [ ] E9. Portal anak yang kukinya dicabut: biarkan `/request` terbuka, cabut HP dari dasbor orang tua, tunggu pembaruan otomatis → halaman pindah ke `/v/unlinked.html` (bukan "Gagal terhubung").

### D. Pasang lewat Dokploy (cara yang dipakai; detail di bagian "Deploy dengan Dokploy" di `server/deploy/README.md`)

Gate otomatis tidak menjalankan Docker di PC ini. Image baru terbukti jalan setelah workflow GitHub Actions dan Dokploy dicoba sungguhan, jadi D1 sampai D3 adalah ujian pertamanya.

- [ ] D1. Setelah branch di-merge ke `main`: tab Actions, workflow **Server image** hijau (`go vet`, `go test`, build amd64 dan arm64, push). Package `ghcr.io/darktama/parentalcontrol-server` punya tag `latest` dan SHA pendek. Package dijadikan **public** (atau Dokploy diberi token `read:packages`).
- [ ] D2. Di Dokploy: aplikasi baru, provider **Docker**, image `ghcr.io/darktama/parentalcontrol-server:latest`. Env: `PCS_DOMAIN`, `PCS_ORIGIN=https://pc.example.com`, `PCS_TZ=Asia/Jakarta`, `PCS_TRUSTED_PROXIES=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16`. Volume Mount `parentalcontrol-data` ke `/data`. Domain `pc.example.com`, port container **8080**, HTTPS Let's Encrypt. DNS catatan A sudah mengarah ke VPS.
- [ ] D3. Deploy: log menampilkan `pcserver started` dengan `tls: proxy`; container berstatus sehat; `curl https://pc.example.com/healthz` menjawab `ok` dengan gembok valid; `http://pc.example.com` dialihkan ke https oleh Traefik.
- [ ] D4. Terminal Dokploy (di dalam container): `pcserver admin-invite`, `pcserver pair --name "PC Rumah"`, `pcserver backup --out /data/backups/manual.db`, dan `pcserver sessions revoke --all` semuanya jalan (tanpa `sudo`). Lalu langkah A1 sampai A3 di bawah dengan perintah itu.
- [ ] D5. Alamat klien di belakang Traefik: salah login passkey berkali-kali dari satu HP tidak mengunci HP lain atau jaringan seluler yang berbeda (batas per alamat, bukan satu alamat bersama). Cek `docker logs` atau tab Logs: alamat di log `enrol verify failed` bukan alamat Traefik (172.x).
- [ ] D6. Tunnel lewat Traefik: PC tersambung dan tetap tersambung lebih dari 10 menit tanpa lalu lintas (ping tiap 20 detik). Tidak ada pengaturan Traefik tambahan.
- [ ] D7. Deploy ulang di Dokploy (tanpa mengubah apa pun): data, passkey, dan HP yang tertaut tetap ada, tunnel tersambung sendiri.
- [ ] D8. Folder `/data/backups` di volume berisi `pcserver-AAAAMMDD.db` pada pagi berikutnya (setelah 03:10 waktu Jakarta). Salin ke PC dengan `docker cp` + `scp` (Bagian D.10 panduan), lalu simpan di luar VPS.
- [ ] D9. Memori container di Dokploy (tab Monitoring) jauh di bawah 100 MB.

Jika memakai Dokploy, lewati V2 sampai V5 di bawah. V1 (DNS), V6 (keamanan VPS) tetap berlaku; V7 diganti D5.

### V. Pasang VPS dengan systemd (cara alternatif, tanpa Dokploy; detail di `server/deploy/README.md`, Bagian 1 sampai 13)

- [ ] V1. DNS: catatan A untuk domain Anda mengarah ke IP VPS (`nslookup pc.example.com`). Di VPS: `sudo ufw allow 22/tcp`, `80/tcp`, `443/tcp`, lalu `sudo ufw enable`. Port 80 dan 443 kosong (`sudo ss -ltnp | grep -E ':(80|443) '`); kalau terpakai, pakai `PCS_TLS_MODE=proxy` dan Caddy atau nginx (Bagian 8 panduan).
- [ ] V2. Di PC ini: `pwsh server\scripts\build.ps1` (gagal kalau lebih dari 25 MB), lalu `scp server\dist\pcserver admin@203.0.113.10:/home/admin/pcserver.new` dan `scp -r server\deploy admin@203.0.113.10:/home/admin/`.
- [ ] V3. Di VPS: `sudo useradd --system --home /var/lib/pcserver --shell /usr/sbin/nologin pcserver`; `sudo mkdir -p /opt/pcserver /etc/pcserver /var/lib/pcserver/backups`; `sudo chown -R pcserver:pcserver /var/lib/pcserver`; `sudo chmod 0700 /var/lib/pcserver /var/lib/pcserver/backups`; `sudo install -m 0755 /home/admin/pcserver.new /opt/pcserver/pcserver`; `sudo cp /home/admin/deploy/pcserver.env.example /etc/pcserver/pcserver.env`, isi `PCS_DOMAIN`; `sudo chown root:pcserver /etc/pcserver/pcserver.env`; `sudo chmod 0640 /etc/pcserver/pcserver.env`; `sudo cp /home/admin/deploy/pcserver.service /etc/systemd/system/`; `sudo systemctl daemon-reload`; `sudo systemctl enable --now pcserver`; `sudo install -m 0755 /home/admin/deploy/pcserver-cli.sh /usr/local/bin/pcserver-cli`.
- [ ] V4. `journalctl -u pcserver -f` menunjukkan sertifikat diambil. `https://pc.example.com/healthz` menjawab `ok` dengan gembok valid. `http://pc.example.com` dialihkan ke https.
- [ ] V5. `ps` atau `htop`: proses `pcserver` memakai jauh di bawah 100 MB.
- [ ] V6. Keamanan VPS (Bagian 9 panduan): login SSH hanya dengan kunci, pembaruan otomatis, tidak ada layanan lain.
- [ ] V7. Mode proxy (hanya kalau dipakai): di belakang Caddy atau nginx, `X-Forwarded-For` hanya dipercaya dari proxy di `PCS_TRUSTED_PROXIES` (default hanya 127.0.0.1); batas percobaan login dan tautan tetap per alamat klien (bukan satu alamat bersama).

### A. Admin pertama dan pairing PC

- [ ] A1. Di VPS: `sudo pcserver-cli admin-invite`. Buka tautan yang tercetak di **HP Anda**, daftarkan passkey dengan sidik jari. Tautan yang sama dibuka lagi ditolak. Halaman tampil dalam bahasa Indonesia, lalu coba dengan bahasa HP English. Lalu `https://pc.example.com/admin`: muncul login, sidik jari, masuk, tapi halaman bilang "PC sedang mati" (belum dipasangkan).
- [ ] A2. Di VPS: `sudo pcserver-cli pair --name "PC Rumah"` mencetak kode (15 menit, sekali pakai, 5 kali salah dibatalkan). Di PC: aplikasi setup (administrator), halaman Status, kartu "VPS (akses dari luar rumah)", isi alamat `https://pc.example.com` dan kode, "Hubungkan". Dalam 10 detik status berubah tersambung. Kode salah tampil sebagai pesan yang jelas (bukan teks galat mentah).
- [ ] A3. Di HP `https://pc.example.com/admin` sekarang menampilkan dashboard. Telegram memberi tahu bahwa sesi admin baru dimulai lewat VPS (kalau notifikasinya dinyalakan di Pengaturan).
- [ ] A4. Pengaturan, Passkey: tambah passkey kedua (HP cadangan atau komputer) lewat "Tambah passkey" atau "Buat tautan passkey" di aplikasi PC (QR, hitung mundur 10 menit, Salin, kedaluwarsa). Menghapus passkey terakhir ditolak. Menghapus satu passkey mengeluarkan semua sesi admin (login ulang).
- [ ] A5. Keluar lalu masuk lagi dengan dan tanpa "Ingat perangkat ini": dengan centang, masih masuk setelah browser ditutup dan setelah service di PC di-restart; tanpa centang, sesi berakhir setelah 12 jam (cek tabel `admin_sessions`, atau tunggu). Cadangkan passkey ke dua perangkat berbeda.
- [ ] A6. Wi-Fi rumah, `http://<IP PC>:5050/admin` masih meminta kode authenticator, "Ingat perangkat ini" bertahan setelah service di-restart, dan 5 kode salah memberi waktu tunggu.
- [ ] A7. Halaman login, undangan, tautan HP, dan "PC sedang mati" benar di ponsel asli (390 px, tema terang dan gelap, bahasa ID dan EN).
- [ ] A8. Cadangkan folder data VPS (rahasia VPS ada di `/var/lib/pcserver`): lihat Bagian 10 panduan.
- [ ] A9. Pairing ulang: `sudo pcserver-cli pair --name "PC Rumah" --replace` membuat kunci baru dan memutus tunnel lama; anak dan perangkat yang sudah tertaut tetap berlaku setelah PC dipasangkan lagi.

### L. Menghubungkan HP anak

- [ ] L1. Di PC masuk sebagai K (anak). Tray atau widget, "Hubungkan HP": muncul QR dan hitung mundur 2:00. Akun administrator tidak bisa membuat tautan.
- [ ] L2. Pindai dengan kamera HP anak: halaman bertanya "Hubungkan HP ini ke akun K?" dengan kolom nama HP. Ketuk Hubungkan: Agent bilang "Terhubung", Telegram bilang "HP baru terhubung ke akun K", Beranda web menampilkan strip HP baru.
- [ ] L3. Di HP itu buka `https://pc.example.com/request`: tampil K, tanpa pilihan "Saya:". Tambahkan `?user=A` dengan tangan: tetap K. Coba kirim ajuan dengan nama A di isi pesan: tetap atas nama K.
- [ ] L4. Buat QR kedua dan tunggu 2 menit 5 detik sebelum dipindai: "Kode kedaluwarsa". Pindai QR baru dua kali: pemindaian kedua gagal. Membuka tautan dari pratinjau pesan (bukan tombol) tidak menghabiskan kodenya. Muat ulang halaman tautan di dalam jendela 2 menit: kode masih berlaku sampai tombol ditekan.
- [ ] L5. Pengaturan, "HP yang terhubung" mencantumkan HP di bawah K (juga terlihat benar di lebar desktop dan tema terang). Tekan "Cabut": tindakan berikutnya di HP itu gagal dan HP menampilkan halaman belum terhubung. Beberapa saat kemudian PC mencatat kejadian pencabutan di Aktivitas.
- [ ] L6. Hubungkan 5 HP ke K (atau simulasikan): HP keenam ditolak dengan pesan jelas. Tautan baru lebih dari 5 per jam untuk K ditolak.
- [ ] L7. Pemeriksaan saudara: masuk sebagai A di PC yang sama (sesi lain), coba mulai tautan sementara jendela K terbuka: QR A hanya untuk A, tidak pernah K.
- [ ] L8. Jendela "Hubungkan HP" di Agent dengan server asli: hitung mundur, tombol buat ulang, status "Terhubung" muncul setelah pindai, dan pesan galat yang benar kalau PC tidak tersambung ke VPS atau VPS belum dipasangkan. Persetujuan HP baru (kalau "perlu persetujuan" dinyalakan): HP menunggu, dan orang tua bisa menyetujuinya dari web (cek di mana tombolnya muncul).
- [ ] L9. Tautan undangan passkey di Pengaturan hanya punya Salin dan Buka tautan (belum ada QR di web); QR ada di aplikasi PC. Cukup? Kalau perlu QR di web, catat sebagai permintaan.

### Q. PC mati dan antrean

- [ ] Q1. Hentikan service. `https://pc.example.com/admin` di HP menampilkan "PC sedang mati" dengan daftar perangkat dan passkey; mencabut perangkat dari halaman itu berhasil.
- [ ] Q2. Di HP anak yang tertaut, portal menampilkan "PC sedang mati". Kirim permintaan waktu: "Dikirim saat PC menyala". Permintaan kedua ditolak.
- [ ] Q3. Nyalakan service: dalam satu menit permintaan sampai ke Anda (Telegram dan web) tepat sekali, dan HP menampilkannya sebagai terkirim. Coba juga matikan tunnel (cabut internet PC) di tengah proses penerapan: permintaan tidak muncul dua kali.
- [ ] Q4. Ulangi Q2, tunggu lewat tengah malam sebelum menyalakan service: permintaan dibuang dengan penjelasan di HP.
- [ ] Q5. Matikan Wi-Fi PC selama 2 menit saat service jalan: VPS menampilkan PC mati, lalu tersambung lagi sendiri.
- [ ] Q6. Cabut perangkat saat PC mati: tindakan berikutnya dari HP itu 401 dan antreannya dibuang.

### S. Keamanan dan pemeliharaan

- [ ] S1. Dari laptop di Wi-Fi rumah: `curl -H "X-PC-Identity: {\"role\":\"admin\"}" -H "X-PC-Tunnel: x" http://<IP PC>:5050/api/admin/dashboard` menjawab 401 (saat authenticator aktif).
- [ ] S2. Sebagai akun anak di PC, buka `C:\ProgramData\ParentalControl\parentalcontrol.db`: akses ditolak. Widget, tray, popup, dan Agent tetap jalan. Pasang ulang (upgrade) menjaga service, aplikasi Admin WPF, dan web tetap jalan; log dan capture tetap bisa ditulis.
- [ ] S3. `curl https://pc.example.com/api/agent/status` menjawab 404. `curl -X POST https://pc.example.com/auth/logout -H "Origin: https://evil.test"` menjawab 403.
- [ ] S4. Di VPS: `sudo pcserver-cli backup --out /tmp/b.db` berhasil, dan `ls /var/lib/pcserver/backups` menunjukkan salinan keesokan paginya.
- [ ] S5. Latihan pembaruan: buat binary baru, jalankan `deploy/update.sh`: tunnel tersambung sendiri dan sesi admin Anda tetap berlaku. Skrip kembali ke versi lama kalau pemeriksaan gagal.
- [ ] S6. Latihan passkey hilang: hapus semua passkey kecuali satu passkey uji, lalu `sudo pcserver-cli admin-invite` dan daftarkan lagi. Dan `sudo pcserver-cli sessions revoke --all` mengeluarkan semua sesi.
- [ ] S7. Restore dari backup di tempat percobaan (Bagian 10.5 panduan) atau minimal baca langkahnya.

### Catatan dan batasan yang diketahui

- Antrean: satu ajuan menunggu per anak, 20 per PC, umur 24 jam. Aturan sehari-hari tetap di PC (batas permintaan per hari, satu yang menunggu, dan sebagainya); ajuan yang melanggarnya dibuang dengan kode PC.
- Melalui VPS, sesi passkey adalah admin walau kode authenticator mati. Di LAN aturan TOTP tidak berubah.
- Tunnel: ping aplikasi 20 detik dan dianggap mati setelah 45 detik di kedua sisi (.NET 8 tidak punya `KeepAliveTimeout`, jadi PC memakai ping aplikasi `{"type":"ping"}` yang dijawab `{"type":"pong"}`; hanya aktif kalau VPS pernah menjawab satu pong).
- Penerapan antrean menulis permintaan dan catatan `applied_queue` dalam satu transaksi.
- Alat `server/cmd/e2eclient` hanya untuk server dev di localhost; jangan diarahkan ke domain asli.
- Web: tautan undangan passkey belum punya QR (Salin dan Buka saja).

## Project 5 — cek manual

Status: semua task project 5 (1–19) selesai dikodekan. Tes otomatis ada di `tests/ParentalControl.Tests/Phase5/` (termasuk `EndToEndChecks.cs`: server Go asli, tunnel asli, dua anak dengan HP, satu anak tanpa HP, passkey virtual, WebSocket; dan `GuardChecks5.cs`), `server/internal/*/*_test.go` dan `tests/web/*.test.mjs`. Yang **tidak** bisa diuji di PC ini: push sungguhan ke HP, pemasangan PWA, iPhone, Dokploy, Telegram sungguhan, dan layar Windows sungguhan. Itulah isi daftar di bawah.

Daftar di bawah disalin dari plan (`docs/superpowers/plans/2026-12-12-project5-family-chat.md`, bagian "Manual checklist for the user") dan sengaja **belum dicentang**; pemilik yang mencentangnya.

Needs the VPS on Dokploy with the image built by GitHub Actions from `feat/project5-family-chat`, the PC running the new build (stop the installed service or run the build in console mode with a scratch `PARENTAL_CONTROL_DATA_DIR` and a free `PARENTAL_CONTROL_WEB_PORT`), an Android phone for the parent, a second Android phone as a child phone, a child Windows account, the Telegram bot, and ideally an iPhone. Tidak ada alat container yang dijalankan di PC ini.

**Deploy and basics**
- [ ] D1. Merge or push the branch so GitHub Actions builds the image; in Dokploy redeploy. The log shows `pcserver started`; `https://<domain>/healthz` answers `ok`.
- [ ] D2. In Dokploy open the app's resource view: memory with the chat idle is under about 80 MB. Open the chat on both phones and send 20 messages: still under about 120 MB.
- [ ] D3. `https://<domain>/manifest.webmanifest` and `/sw.js` load; `/sw.js` answers with `Cache-Control: no-cache`.

**Chat**
- [ ] C1. Parent phone: sign in with the passkey; `/` opens the chat. The group "Keluarga" and one direct chat per child exist.
- [ ] C2. Child phone (linked in project 4): `/` opens the chat; the child sees the group and their own direct chat only.
- [ ] C3. Send text and emoji both ways; replies quote; "Dibaca" appears when the other side opens the thread; in the group it counts "n/m".
- [ ] C4. Send a photo from the child phone: it is compressed (check the size in the thread info, about 100–300 KB), shows a thumbnail, opens full size. A second child cannot open the image URL.
- [ ] C5. The line "Orang tua dapat membaca semua obrolan." is visible in the child's chats. The admin can open every child's direct chat.
- [ ] C6. Delete a message as admin (tombstone) and as a child within 15 minutes; after 15 minutes the child's delete is refused.
- [ ] C7. Turn the phone's Wi-Fi off and on, and put the app in the background for a minute: messages sent meanwhile arrive in order without duplicates.

**Push**
- [ ] P1. Parent phone: allow notifications from the chat's prompt. Lock the phone, send a message from the child phone: a notification shows the sender and the first words; tapping it opens the thread.
- [ ] P2. With the thread open and visible no push arrives; three quick messages while locked arrive as one "3 pesan baru".
- [ ] P3. Child quiet hours (21:30–06:30): an admin message at night makes no push; a request card to the admin still does.
- [ ] P4. "Sembunyikan isi" on a device hides the text in notifications.
- [ ] P5. (iPhone, if available) After Add to Home Screen, push works from the installed app only. Note the result; it is best effort.

**Install**
- [ ] I1. Android Chrome, normal tab: the banner "Pasang aplikasi" shows. Link a phone: right after linking the button opens the native install dialog in one tap. After install, the app is still linked and signed in.
- [ ] I2. (iPhone) In Safari, the unlinked page shows the Add to Home Screen steps before the scan control; after installing, open the app from the home screen, scan the QR or type the 6-digit code: linked inside the app.
- [ ] I3. Airplane mode: the app shell opens with "Tidak ada koneksi"; no chat data or API response is shown from a cache (check in DevTools → Application → Cache Storage: only shell files).

**Parental features**
- [ ] R1. Child phone: "Waktu & jadwal" shows remaining time counting down while the PC is on; turn the PC off: it changes to "per HH:mm".
- [ ] R2. Child asks for +30 minutes: a card reaches the parent (push too). Approve partially with 15: the child gets +15 and both sides show "Disetujui sebagian". The same decision made from Telegram updates the card.
- [ ] R3. With the PC off, the child asks: the card says "Dikirim saat PC menyala". Start the PC: within a minute it becomes a normal pending card, once.
- [ ] R4. Reject with a quick reason: the child sees the reason. "Minta libur" produces a day-off card; approving it creates the schedule exception for that date.
- [ ] R5. Turn request between siblings: refuse on the PC (or wait 5 minutes): a turn card appears for the parent; approving it moves the turn.
- [ ] R6. Quick actions: +15, −15, lock, pop-up message each work and leave a line in the child's chat; with the PC off the buttons are disabled with "PC mati".
- [ ] R7. The admin's child panel shows who is using the PC now.

**Mandatory phone link**
- [ ] M1. A child without a linked phone (mode Required): after sign-in the "Hubungkan HP" window opens by itself, without "Nanti". Time spent on it does not reduce the day's quota.
- [ ] M2. After 15 minutes of use the full-screen QR appears; leave it alone for 3 minutes: the child is logged off. Pull the Agent's process from Task Manager while it shows: the screen locks within a minute.
- [ ] M3. Scan the QR with the child phone while the cover shows: it closes at once and the rest of the day's quota is available.
- [ ] M4. Mode Remind: the window has "Nanti" and does not return until tomorrow. Mode Off: nothing opens.
- [ ] M5. Unplug the PC's network while a Required child is over 15 minutes: the cap lifts and the Beranda shows the event "Batas HP dilewati untuk <anak>: VPS tidak terjangkau". Plug it back in: the cover returns if the phone is still unlinked.
- [ ] M6. Link a second phone for the same child: it waits for approval with a card; approve: the new phone works and the old one is signed out; reject: the old one keeps working.
- [ ] M7. Admin page → child → "Buat tautan HP" for a child who is logged off: QR and code appear, work once within 10 minutes.
- [ ] M8. Set a PIN for a child: the phone asks for it after being idle 30 minutes; 5 wrong tries lock it for 15 minutes.

**Offline outbox**
- [ ] O1. Child phone in airplane mode: type two messages and one request for extra time. Each shows a clock icon; the request shows as waiting. Turn airplane mode off: they arrive in order, once each, the clocks become ticks, and the parent gets one request card.
- [ ] O2. Repeat while killing the connection exactly when sending (toggle the network fast several times): no duplicate message and no duplicate request card.
- [ ] O3. Type a message offline, then sign out (or have the parent revoke the phone): the outbox is cleared and nothing is sent later.
- [ ] O4. Leave an offline request pending for more than 24 hours: it is dropped with a notice instead of being sent.

**VPS monitor**
- [ ] V1. In Dokploy stop the app for 3 minutes, start it: no Telegram message. Stop it for 7 minutes: exactly one "VPS tidak terjangkau" message at about 5 minutes; start it: exactly one recovery message with the length.
- [ ] V2. Restart the PC service during an outage: still one alert in total. Unplug the PC's network for 10 minutes while the VPS is fine: no VPS alert.
- [ ] V3. Dokploy restarts a crashed container by itself (stop the process inside the container): the tunnel reconnects and, if it was short, no alert.
- [ ] V4. Set the alert minutes to 0 in Settings: no message for a test outage.

**PC**
- [ ] A1. As the child on the PC: Agent tray/widget "Obrolan" opens the chat in a Windows app-style window with no name picker; history matches the phone; a message from the parent shows a dot on the tray icon.
- [ ] A2. "Permintaan" opens the ask sheet. A sibling signed in on the same PC (another Windows session) gets their own identity, never the first child's.
- [ ] A3. The old LAN `/request` page has no "Saya:" picker; from a LAN phone with no link it explains how to link.

**Retention and disk**
- [ ] T1. Settings shows the disk bar and the chat's size. Choosing 1 month shows "akan menghapus X pesan dan Y foto" before saving.
- [ ] T2. Run the retention now with a short period on test data: old messages and photos disappear, recent ones stay; the folder size drops.
- [ ] T3. `pcserver backup` still works; a restored backup keeps push subscriptions valid (same VAPID keys).

**Security**
- [ ] S1. `curl https://<domain>/api/chat/msgs?conv=1` without a cookie is 401. `curl https://<domain>/api/agent/status` is still 404.
- [ ] S2. From a child session, try the other child's direct conversation id in the URL: 404.
- [ ] S3. Open `wss://<domain>/ws/chat` from a page on another origin: refused.
- [ ] S4. Telegram still delivers every alert as before.

## 7. Keputusan yang sudah dibuat (2026-12-10)

| Topik | Keputusan |
|---|---|
| Palet | AnyLeap Ink & Gold. Dark memakai nilai AnyLeap persis. Light diturunkan dari dark. Nilai ada di tabel Task 1 pada plan. |
| Tema | Mengikuti sistem, dengan toggle manual Sistem / Terang / Gelap. Disimpan per perangkat di `pc.theme`. |
| Bahasa | Switch ID/EN per perangkat di `pc.lang`. Default mengikuti `language_preset` server. |
| Teknologi web | File statis (HTML, CSS, ES modules). Tanpa build Node. |
| Istilah pengguna | Satu istilah: "tambahan waktu" / "extra time". Identifier kode dan kolom DB tidak berubah. |
| `/request` | Hanya dipindah ke file statis + token, tanpa redesign besar, karena chat project 5 akan menggantinya. |

Dua keputusan terakhir menutup dua item terbuka di bagian "Urutan dan keputusan terbuka" pada roadmap. **Roadmap belum diperbarui.**

## 8. Cara kerja

- Implementasi dijalankan lewat Orca worker (`/orchestration`), mengikuti `~/.claude/ORCHESTRATION-RULES.md`.
- Model worker:
  - Sonnet 5.5 untuk backend dan pekerjaan kompleks;
  - Haiku 5.5 untuk frontend dan perubahan kecil.
- Setiap worker memakai `--worktree new-child` sendiri.
- Coordinator mereview diff, merge ke branch fase, lalu menjalankan ulang gate.
- Tes yang flaky: assertion `UpdateService CheckForUpdatesAsync` memanggil GitHub API dan bisa gagal dengan "Forbidden" (rate limit). Jalankan ulang sekali.

## 9. Cleanup

Setelah branch fase di-merge, hapus worktree child Orca dengan `orca worktree rm`. Selain daftar fase 2a di bawah, ada juga worktree `p2b-*` dan `p2c-*`.

Lokasi: `C:/Users/DarkTama/orca/workspaces/WindowsParentalControl-DarkTama/`

- [ ] `p2a-t1-tokens`
- [ ] `p2a-t2-assets`
- [ ] `p2a-t3-i18n`
- [ ] `p2a-t4-login`
- [ ] `p2a-t5-admin`
- [ ] `p2a-t6-request`
