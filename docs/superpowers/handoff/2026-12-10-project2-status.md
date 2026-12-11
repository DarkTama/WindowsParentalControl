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
| Spec project 1 | `docs/superpowers/specs/2026-12-10-project1-fork-fixes-design.md` |
| Plan project 1 | `docs/superpowers/plans/2026-12-10-project1-fork-fixes.md` |

## 3. Status project

| No | Project | Status | Catatan |
|---|---|---|---|
| 1 | Fork fixes | Kode selesai, sudah di-push ke `main` pada `8a0cfdf` | Lihat item terbuka di bawah |
| 2 | UI redesign | Fase 2a, 2b, 2c selesai dikodekan di branch lokal (belum di-push, belum di-merge ke `main`) | Cek manual pengguna belum dilakukan |
| 3 | Pengecualian jadwal, giliran, aplikasi yang sering dipakai | Selesai dikodekan di branch lokal `feat/project3-flows-turns` (belum di-push, belum di-merge ke `main`) | Cek manual pengguna belum dilakukan: bagian "Project 3 — cek manual" |
| 4 | - | Belum dimulai | |
| 5 | - | Belum dimulai | Slot tab 5 di web disiapkan untuk Chat |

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
