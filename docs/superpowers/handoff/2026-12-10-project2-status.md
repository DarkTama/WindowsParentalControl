# Handoff: Parental Control v2, status project 2 (UI redesign)

Tanggal: 2026-12-10

Dokumen ini untuk siapa pun (orang atau agent) yang melanjutkan pekerjaan tanpa konteks percakapan sebelumnya.

## 1. Mulai dari sini

1. Baca roadmap (sumber kebenaran, 5 project). Keputusan project tercatat di sana.
2. Baca spec project 2 dan plan fase 2a.
3. Jangan tanya ulang soal scope sebelum membaca roadmap dan plan.

## 2. Tautan penting

| Dokumen | Lokasi |
|---|---|
| Roadmap Parental Control v2 (Claude Doc, sumber kebenaran) | https://claude.ai/artifact/4L39i9hG1YP3ViMg36GVD9 |
| Mockup UI (kanvas Ink & Gold, 10 board) | https://claude.ai/artifact/J9n8A5d1gU1P1n8MUxLPH7 |
| Spec project 2 | `docs/superpowers/specs/2026-12-10-project2-ui-redesign-design.md` |
| Plan fase 2a | `docs/superpowers/plans/2026-12-10-project2a-foundation.md` |
| Spec project 1 | `docs/superpowers/specs/2026-12-10-project1-fork-fixes-design.md` |
| Plan project 1 | `docs/superpowers/plans/2026-12-10-project1-fork-fixes.md` |

## 3. Status project

| No | Project | Status | Catatan |
|---|---|---|---|
| 1 | Fork fixes | Kode selesai, sudah di-push ke `main` pada `8a0cfdf` | Lihat item terbuka di bawah |
| 2 | UI redesign | Fase 2a selesai di branch lokal `feat/project2a-foundation` (belum di-push) | Fase 2b dan 2c belum punya plan |
| 3 | - | Belum dimulai | |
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

## 5. Sign-off fase 2a (kerjakan dulu)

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
- [ ] Portal anak: countdown berjalan; user konsol tanpa batasan → redirect ke `/admin`; `?user=` berfungsi; permintaan pending; batas harian tercapai; offline.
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

## 6. Fase berikutnya

### Fase 2b: plan redesign web admin

Tulis plan dari spec bagian 4 (Web admin structure) dan mockup.

Keputusan yang sudah dibuat:

- 4 tab: **Beranda**, **Jadwal**, **Aktivitas**, **Pengaturan**. Slot 5 disisakan untuk Chat (project 5).
- Tampilan layar dibuka dari tombol "Layar" di kartu anak.
- Editor jadwal adalah halaman sendiri, dengan sticky save bar.
- Kunci, pesan, dan tolak memakai bottom sheet.
- State kosong, error, offline, dan loading mengikuti mockup.
- Kartu permintaan, sheet tolak, dan sheet pesan ditaruh di `js/components/` agar chat project 5 bisa memakainya ulang.
- Pengaturan dipindah dari WPF: interval peringatan, batas permintaan harian, preset balasan.

### Fase 2c: plan WPF dan agent

Tulis plan dengan isi:

- `Tokens.Dark.xaml` dan `Tokens.Light.xaml` dengan nilai yang sama seperti `tokens.css`, ditambah tes paritas.
- Ganti tema lewat `SystemEvents.UserPreferenceChanged` / `AppsUseLightTheme`.
- WPF menjadi wizard first-run 4 langkah, plus halaman status dengan tombol "Buka dashboard web".
- Hapus `DashboardView` dan `UserDetailView` setelah web mencakup fungsinya.
- Restyle widget dan dialog agent.

### Skill yang disebut di roadmap untuk project 2

- `ui-ux-pro-max`, `emil-design-eng`, `mobile-native`, `break-ui` (terpasang di `~/.agents/skills`)
- `dataviz`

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

Setelah branch fase 2a di-merge, hapus worktree child Orca berikut dengan `orca worktree rm`. Commit mereka sudah ter-merge.

Lokasi: `C:/Users/DarkTama/orca/workspaces/WindowsParentalControl-DarkTama/`

- [ ] `p2a-t1-tokens`
- [ ] `p2a-t2-assets`
- [ ] `p2a-t3-i18n`
- [ ] `p2a-t4-login`
- [ ] `p2a-t5-admin`
- [ ] `p2a-t6-request`
