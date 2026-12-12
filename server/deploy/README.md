# Panduan memasang server VPS ParentalControl (pcserver)

Panduan ini untuk pemula. Kerjakan langkahnya dari atas ke bawah, satu per satu.
Setiap perintah ditulis di dalam kotak kode. Ketik perintahnya, lalu tekan Enter.
Jangan ketik tanda `$` atau `#` di depan perintah; itu hanya penanda.

Contoh di panduan ini memakai nilai pengganti yang harus Anda ganti sendiri:

| Yang ditulis di panduan | Ganti dengan |
|---|---|
| `pc.example.com` | nama domain Anda, misalnya `pc.nama-keluarga.my.id` |
| `203.0.113.10` | alamat IP VPS Anda (dari halaman penyedia VPS) |
| `admin` | nama user Anda di VPS (biasanya yang dibuat saat VPS dibuat) |

---

## Deploy dengan Dokploy (cara yang disarankan)

Bagian ini untuk VPS yang sudah memakai **Dokploy**. Server dibuat menjadi image Docker oleh GitHub Actions, lalu Dokploy hanya mengunduh dan menjalankannya, sama seperti aplikasi Anda yang lain. Di VPS tidak ada yang perlu dikompilasi, dan di PC Anda tidak perlu Docker.

Cara lama (file program + systemd) tetap ada di **Bagian 1 sampai 13** di bawah sebagai alternatif. Pilih salah satu cara saja untuk satu VPS.

### D.0 Gambaran singkat

| Hal | Nilai |
|---|---|
| Nama image | `ghcr.io/darktama/parentalcontrol-server` |
| Tag | `latest` (versi terbaru dari `main`), `1.2.3` (dari tag `server-v1.2.3`), dan 7 huruf awal SHA commit, misalnya `a1b2c3d` |
| Platform | linux/amd64 dan linux/arm64 |
| Port di dalam container | **8080** (HTTP biasa; HTTPS diurus Traefik milik Dokploy) |
| Folder data | `/data` (database SQLite dan `backups/`) |
| Mode | `PCS_TLS_MODE=proxy` (sudah menjadi default di image) |
| User di container | `pcserver` (bukan root) |

Traefik memegang port 80 dan 443 dan mengurus sertifikat Let's Encrypt. Server kita **tidak** membuka port itu.

### D.1 Image dibuat otomatis oleh GitHub Actions

Workflow `.github/workflows/server-image.yml` berjalan saat:

- ada push ke `main` yang mengubah isi `server/`;
- ada tag yang diawali `server-v` (misalnya `git tag server-v1.0.0` lalu push tag itu);
- Anda menjalankannya sendiri: GitHub, tab **Actions**, **Server image**, **Run workflow**.

Sebelum membuat image, workflow menjalankan `go vet` dan `go test`. Jika tes gagal, image tidak dibuat. Setelah selesai, image ada di GitHub, halaman profil Anda, tab **Packages**, `parentalcontrol-server`.

Rilis Windows (`release.yml`) tidak terpengaruh: ia hanya jalan untuk tag `v*`.

### D.2 Buat package bisa diunduh Dokploy

Package GHCR yang baru dibuat berstatus **private**. Ada dua pilihan. **Disarankan: jadikan public.** Image hanya berisi program, tanpa rahasia (semua rahasia ada di pengaturan Dokploy dan di volume), dan Dokploy jadi tidak perlu kata sandi.

**Pilihan 1 (disarankan): public**

1. GitHub, foto profil, **Your profile**, tab **Packages**, buka `parentalcontrol-server`.
2. **Package settings**, paling bawah **Danger Zone**, **Change visibility**, pilih **Public**, ketik nama package untuk konfirmasi.

**Pilihan 2: tetap private**

1. GitHub, **Settings**, **Developer settings**, **Personal access tokens**, **Tokens (classic)**, **Generate new token**. Centang hanya **read:packages**. Simpan tokennya.
2. Nanti di Dokploy (langkah D.3) isi **Registry URL** `ghcr.io`, **Username** nama GitHub Anda, dan **Password** token tadi. Jangan simpan token itu di repositori.

### D.3 Buat aplikasi di Dokploy

1. DNS dulu: buat catatan **A** untuk `pc.example.com` ke alamat IP VPS (lihat Bagian 3.6), tunggu sampai `nslookup pc.example.com` benar.
2. Di Dokploy: **Projects**, pilih atau buat project, **Create Service**, **Application**. Beri nama, misalnya `parentalcontrol-server`.
3. Buka aplikasi itu, tab **General**, bagian **Provider**, pilih **Docker**.
4. **Docker Image**: `ghcr.io/darktama/parentalcontrol-server:latest`. Jika package private, isi juga username dan password dari D.2. Simpan (**Save**).

Jangan tekan **Deploy** dulu. Isi dulu env, volume, dan domain di langkah berikut.

### D.4 Environment (variabel lingkungan)

Tab **Environment**, isi satu baris per variabel (format `NAMA=nilai`, tanpa tanda kutip), lalu **Save**.

| Variabel | Isi | Keterangan |
|---|---|---|
| `PCS_DOMAIN` | `pc.example.com` | **Wajib.** Domain Anda. Passkey terikat pada domain ini; jangan diubah setelah passkey dibuat. |
| `PCS_ORIGIN` | `https://pc.example.com` | **Wajib di Dokploy.** Alamat web lengkap dengan `https://`. Pemeriksaan asal (CSRF) dan WebAuthn memakainya. Tanpa garis miring di akhir. |
| `PCS_TZ` | `Asia/Jakarta` | Zona waktu yang menentukan "hari ini" untuk permintaan waktu dan jam backup. Image sudah berisi data zona waktu. |
| `PCS_TRUSTED_PROXIES` | `10.0.0.0/8,172.16.0.0/12,192.168.0.0/16` | **Wajib di Dokploy.** Alamat jaringan Docker tempat Traefik berada. Lihat catatan di bawah. |
| `PCS_BACKUP_KEEP` | `7` | Jumlah backup harian yang disimpan. Opsional (default 7). |
| `PCS_DEVICE_IDLE_DAYS` | `180` | Hari sebuah HP boleh tidak dipakai. Opsional. |
| `PCS_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, atau `error`. Opsional. |
| `PCS_TUNNEL_PATH` | `/tunnel` | Biarkan default. |

Yang **tidak** perlu diisi karena sudah ada di image: `PCS_TLS_MODE=proxy`, `PCS_HTTPS_ADDR=:8080`, `PCS_DATA_DIR=/data`.

**Kenapa `PCS_TRUSTED_PROXIES` penting.** Di belakang Traefik, setiap permintaan datang dari alamat container Traefik di jaringan Docker, bukan dari `127.0.0.1`. Jika variabel ini kosong, server menganggap semua pengunjung punya satu alamat yang sama, sehingga batas percobaan login dan penundaan setelah salah login berlaku untuk semua orang sekaligus. Dengan nilai di atas, server memercayai header `X-Forwarded-For` dari Traefik dan memakai alamat paling kanan yang bukan proxy tepercaya. Header palsu yang ditulis pengunjung di sebelah kiri diabaikan. Tiga rentang di atas adalah rentang alamat pribadi yang dipakai Docker; koneksi dari internet tidak pernah berasal dari sana. Jika nanti ada CDN atau proxy lain di depan Traefik, tambahkan rentang alamat miliknya.

### D.5 Volume untuk `/data`

Semua data (database dan backup) ada di `/data`. Tanpa volume, data hilang setiap deploy ulang.

1. Aplikasi, tab **Advanced**, bagian **Volumes**, **Add Volume**.
2. Tipe: **Volume Mount** (bukan Bind Mount). **Volume Name**: `parentalcontrol-data`. **Mount Path**: `/data`. Simpan.

Volume bertipe Volume Mount otomatis mewarisi pemilik folder `/data` dari image (user `pcserver`). Jika Anda memakai Bind Mount ke folder di VPS, folder itu harus dimiliki user dengan UID 10001, kalau tidak server gagal membuat database: `sudo chown -R 10001:10001 /folder/anda && sudo chmod 0700 /folder/anda`.

### D.6 Domain dan sertifikat HTTPS

1. Aplikasi, tab **Domains**, **Add Domain**.
2. **Host**: `pc.example.com`. **Path**: `/`. **Container Port**: `8080`.
3. **HTTPS**: nyalakan. **Certificate Type**: `Let's Encrypt`.
4. Simpan.

Traefik meminta sertifikat sendiri setelah aplikasi berjalan dan DNS benar. Port 80 di VPS harus terbuka dari internet (Dokploy biasanya sudah begitu), karena Let's Encrypt memeriksa lewat port itu.

### D.7 Deploy dan periksa

1. Tekan **Deploy**. Lihat tab **Logs**: ada baris `pcserver started` dengan `"tls":"proxy"` dan `"addr":":8080"`.
2. Tab **General** (atau daftar container) menunjukkan status sehat setelah sekitar 10 detik; image punya pemeriksaan kesehatan ke `/healthz`.
3. Dari PC, PowerShell:

   ```
   curl https://pc.example.com/healthz
   ```

   Jawabannya harus `ok`. Jika sertifikat belum siap, tunggu satu sampai dua menit lalu coba lagi.

### D.8 Pairing PC dan passkey admin pertama (lewat terminal Dokploy)

Buka aplikasi di Dokploy, tab **Terminal** (kadang di bawah **Advanced** atau **Monitoring**, tergantung versi). Pilih shell `sh`. Terminal ini berjalan di dalam container, dengan env yang sama seperti server, jadi cukup ketik:

```
pcserver admin-invite
```

Layar menampilkan alamat undangan (berlaku 10 menit, sekali pakai, jangan dibagikan). Buka di HP, daftarkan passkey (lihat Bagian 7).

```
pcserver pair --name "PC Rumah"
```

Layar menampilkan kode pairing (berlaku 15 menit, sekali pakai). Masukkan di aplikasi setup di PC (lihat Bagian 6.2) dengan alamat `https://pc.example.com`.

Perintah lain yang sama:

| Perintah | Fungsi |
|---|---|
| `pcserver pair --name "PC Rumah" --replace` | Pairing ulang: kunci baru, tunnel lama diputus. |
| `pcserver sessions revoke --all` | Keluarkan semua sesi admin. |
| `pcserver backup --out /data/backups/manual.db` | Backup manual sekarang juga. |

Di panduan systemd perintahnya diawali `sudo pcserver-cli`; di Dokploy cukup `pcserver` tanpa `sudo`.

### D.9 Memperbarui server

Setiap kali kode di `server/` berubah dan masuk ke `main`, GitHub Actions membuat image `latest` yang baru. Untuk memasangnya:

1. Tunggu workflow **Server image** di tab **Actions** hijau.
2. Di Dokploy, buka aplikasi, tekan **Deploy** (atau **Redeploy**). Dokploy mengunduh image terbaru dan mengganti container. Volume tidak disentuh, jadi data dan passkey tetap ada. Tunnel PC tersambung sendiri dalam beberapa detik.

**Otomatis lewat webhook (opsional).** Dokploy menyediakan Webhook URL per aplikasi (tab **Deployments**, bagian **Webhook URL** atau **Auto Deploy**; letaknya bisa berbeda antarversi). Anda bisa memanggil URL itu dari akhir workflow supaya deploy berjalan sendiri setelah image selesai. Simpan URL itu sebagai secret repositori (misalnya `DOKPLOY_WEBHOOK_URL`), jangan di file workflow. Untuk server yang dipakai satu keluarga, deploy manual setelah mengecek hasilnya lebih aman, jadi webhook tidak diaktifkan secara default.

Untuk mundur ke versi lama: ubah **Docker Image** menjadi tag tertentu, misalnya `ghcr.io/darktama/parentalcontrol-server:a1b2c3d`, lalu Deploy.

### D.10 Backup

- Server membuat salinan database tiap hari pukul 03:10 (mengikuti `PCS_TZ`) di `/data/backups/` di dalam volume, bernama `pcserver-AAAAMMDD.db`, dan menyimpan `PCS_BACKUP_KEEP` terakhir.
- Folder itu ada di volume `parentalcontrol-data`, yang berada di disk VPS yang sama. Itu **belum** aman dari disk rusak atau VPS hilang. Simpan juga salinan di luar VPS.

Salin ke PC (di PC, PowerShell). Langkah 1 dijalankan di VPS lewat SSH:

```
ssh admin@203.0.113.10
docker ps --format '{{.Names}}' | grep -i parentalcontrol
docker cp NAMA-CONTAINER:/data/backups/. /home/admin/salinan-pcserver/
exit
```

`NAMA-CONTAINER` adalah nama yang muncul dari perintah kedua. Lalu di PC:

```
scp -r admin@203.0.113.10:/home/admin/salinan-pcserver C:\Backup\pcserver
```

Hapus `/home/admin/salinan-pcserver` di VPS setelah diunduh. Alternatif: Dokploy punya fitur backup volume ke penyimpanan S3 di beberapa versi (cari **Volume Backups** di menu project); jika ada, itu bisa dipakai sebagai salinan di luar VPS.

**Memulihkan:** hentikan aplikasi di Dokploy (**Stop**), taruh file backup sebagai `/data/pcserver.db` di volume (lewat `docker cp` ke container yang berjalan sementara, atau ke folder volume di `/var/lib/docker/volumes/parentalcontrol-data/_data/`), hapus `pcserver.db-wal` dan `pcserver.db-shm` jika ada, pastikan pemiliknya UID 10001, lalu **Start**. Akibatnya sama seperti Bagian 10.5.

### D.11 Catatan Traefik

- **WebSocket (tunnel PC)** lewat Traefik tanpa pengaturan tambahan: Traefik meneruskan permintaan `Upgrade` apa adanya. Tidak perlu middleware atau label khusus.
- **Waktu tunggu (timeout).** Setelah koneksi di-upgrade menjadi WebSocket, Traefik tidak memotongnya karena diam. Lagi pula tunnel mengirim ping tiap 20 detik dan dianggap mati setelah 45 detik tanpa balasan, jauh lebih pendek dari batas diam default Traefik (180 detik). Jika Anda mengubah batas waktu entrypoint Traefik, jangan kurangi di bawah 60 detik.
- **Header `Host` dan `Origin`** diteruskan utuh, jadi pemeriksaan asal dan passkey berjalan normal selama `PCS_DOMAIN` dan `PCS_ORIGIN` sama dengan domain di Dokploy.
- **Satu domain, satu aplikasi.** Jangan pasang dua aplikasi di domain yang sama.
- Server menolak start jika `PCS_TRUSTED_PROXIES` berisi nilai yang bukan alamat atau CIDR. Lihat tab **Logs** bila container terus restart.

### D.13 Chat keluarga (project 5): variabel baru, ukuran volume, foto, kunci push

Chat memakai server yang sama dan database yang sama; tidak ada layanan baru yang perlu dibuat di Dokploy. Yang perlu Anda ketahui:

**Variabel baru** (tab Environment, semuanya opsional):

| Variabel | Isi | Keterangan |
|---|---|---|
| `PCS_RETENTION_TIME` | `03:40` | Jam harian (HH:MM, mengikuti `PCS_TZ`) pembersihan pesan dan foto lama. Dijalankan setelah backup pukul 03:10. Lamanya pesan disimpan (1, 2, 3, 6, atau 12 bulan; default 3) diatur di Pengaturan di PC, bukan di sini. |

Alamat pengirim notifikasi push (subjek VAPID) diambil dari `PCS_ORIGIN`; tidak ada variabel `PCS_VAPID_SUBJECT`. Pasangan kunci VAPID dibuat sendiri saat server pertama kali menyala dan disimpan di database, jadi backup yang dipulihkan membawa kunci yang sama dan langganan push di HP tetap berlaku.

**Ukuran volume `/data`.** Database tetap kecil (teks pesan). Yang membesar adalah foto. Satu foto dikompres di HP, biasanya 100 sampai 300 KB (batas keras 1,5 MiB ditambah gambar kecil), dan satu anak boleh mengirim paling banyak 30 foto per hari. Hitungan kasar dengan retensi 3 bulan: 10 foto per hari per anak, 200 KB masing-masing, sekitar 180 MB per anak; batas terburuk (30 foto per hari, semuanya besar) sekitar 4 GB per anak. Untuk dua atau tiga anak, volume 5 GB sudah longgar; pilih lebih besar jika Anda menaikkan retensi. Server menolak unggahan foto bila disk tinggal kurang dari 10% kosong, dan Pengaturan di PC menampilkan batang disk dan ukuran chat.

**Folder foto.** Foto ada di `/data/chat/img/` di dalam volume yang sama (di panduan systemd: `/var/lib/pcserver/chat/img/`). Folder ini **tidak** ikut backup harian atau `pcserver backup`, yang hanya menyalin database. Artinya: setelah memulihkan backup, pesan kembali tetapi foto yang tidak ada lagi di volume tampil sebagai gambar hilang. Foto sengaja dianggap boleh hilang. Jika Anda ingin menyimpannya, salin folder itu sendiri bersama salinan backup di luar VPS (D.10).

**Enkripsi disk.** Pesan dan foto anak tersimpan sebagai berkas biasa di VPS. Jika penyedia VPS Anda menawarkan enkripsi disk atau volume, aktifkan; kalau tidak, anggap isi chat terbaca oleh siapa pun yang memegang disk atau snapshot VPS, dan simpan salinan backup di luar VPS dengan kata sandi. Lebih baik lagi jangan menyimpan lebih lama dari yang perlu: pilih retensi yang pendek.

**Memori (RAM).** Perkiraan: di bawah sekitar 80 MB saat chat tidak dipakai, dan di bawah sekitar 120 MB dengan dua HP aktif mengirim pesan. Server berjalan sebagai satu proses, tanpa cgo. Lihat angkanya di tampilan resource aplikasi di Dokploy (cek D2 di daftar cek project 5).

**Memutar kunci push (VAPID).** Hanya perlu jika kunci privat diduga bocor. Di terminal Dokploy (lihat D.8):

```
pcserver push rotate-keys
```

Kunci baru ditulis ke database; server yang sedang jalan memakainya pada push berikutnya. Semua langganan lama tidak berlaku lagi, dan setiap HP berlangganan ulang otomatis saat chat dibuka berikutnya (anak atau orang tua tidak perlu berbuat apa-apa selain membuka chat sekali). Setelah memulihkan backup lama, kunci ikut kembali ke nilai di backup itu.

**Pemeriksaan kesehatan.** `GET /healthz` tetap menjawab `ok` untuk pemeriksaan container. `GET /healthz?deep=1` juga menguji database dan menulis lalu menghapus satu berkas kecil di `/data`; bila salah satunya gagal, ia menjawab 503 dengan kode `db` atau `disk` saja. PC memakainya setiap menit untuk memberi tahu Anda lewat Telegram bila VPS tidak terjangkau lebih dari lima menit (angkanya di Pengaturan).

### D.12 Masalah umum di Dokploy

| Gejala | Penyebab yang paling mungkin | Yang dilakukan |
|---|---|---|
| Dokploy gagal mengunduh image (`denied` atau `unauthorized`) | Package masih private, atau token salah | Ulangi D.2 |
| Container restart terus, log menyebut `permission denied` di `/data` | Bind Mount dengan pemilik salah | Pakai Volume Mount (D.5) atau `chown` ke UID 10001 |
| Log menyebut `PCS_DOMAIN` kosong | Env belum disimpan, atau belum Deploy ulang | Isi env, Save, lalu Deploy |
| Browser menampilkan sertifikat salah atau `404 page not found` | Domain belum dibuat di tab Domains, DNS belum benar, atau port container bukan 8080 | Cek D.6 |
| Passkey gagal, atau semua POST ditolak `403` | `PCS_ORIGIN` tidak sama dengan alamat yang dibuka di browser | Samakan, lalu Deploy ulang |
| Setelah beberapa salah login, **semua** orang terkunci | `PCS_TRUSTED_PROXIES` kosong atau tidak mencakup alamat Traefik | Isi seperti D.4 |
| `pcserver: command not found` di terminal | Terminal dibuka di host, bukan di container aplikasi | Buka tab **Terminal** milik aplikasi itu |

Daftar cek akhir ada di Bagian 13 (lewati yang khusus ufw dan SSH jika Dokploy sudah mengurusnya), ditambah di sini: `/healthz` menjawab `ok` lewat HTTPS, `PCS_TRUSTED_PROXIES` terisi, volume `/data` terpasang, satu salinan backup sudah dipindahkan ke luar VPS.

---

## Cara alternatif: file program dan systemd (Bagian 1 sampai 13)

Bagian di bawah ini untuk VPS tanpa Dokploy: program dikompilasi di PC, disalin ke VPS, dan dijalankan oleh systemd. Jika Anda memakai Dokploy, lewati semuanya kecuali perlu referensi (misalnya Bagian 10.5 untuk memulihkan).

---

## Bagian 1. Yang Anda perlukan

1. **Satu VPS** dengan Linux Ubuntu 24.04 LTS atau Debian 12, RAM minimal 1 GB, dan akses SSH.
2. **Satu nama domain** yang Anda kuasai, misalnya `pc.example.com`.
3. **Akses ke pengaturan DNS** domain itu (biasanya di tempat Anda membeli domain).
4. **PC Windows ini** dengan PowerShell 7 (`pwsh`) dan Go terpasang. Go hanya dipakai untuk membuat file program di PC; VPS tidak perlu Go.
5. **Aplikasi terminal SSH.** Windows 10 dan 11 sudah punya `ssh` dan `scp`. Cek dengan mengetik `ssh -V` di PowerShell.

---

## Bagian 2. Pilih cara HTTPS

Server ini bisa berjalan dengan dua cara. Pilih salah satu.

| Cara | Kapan dipakai | Isi `PCS_TLS_MODE` |
|---|---|---|
| **A. Otomatis (autocert)** | VPS hanya untuk aplikasi ini. Port 80 dan 443 kosong. Ini cara yang disarankan. | `autocert` |
| **B. Di belakang Caddy atau nginx** | VPS sudah punya situs lain yang memakai port 443. | `proxy` |

Cek apakah port 80 dan 443 sudah dipakai. Login ke VPS dulu (Bagian 3.1), lalu ketik:

```
sudo ss -ltnp | grep -E ':(80|443) '
```

- Jika **tidak ada tulisan apa pun**, pakai cara **A**. Ikuti Bagian 3 sampai 7.
- Jika **ada tulisan** (misalnya `caddy` atau `nginx`), pakai cara **B**. Ikuti Bagian 3 sampai 7, lalu baca Bagian 8.

Cara A dan cara B sama-sama memakai satu pengaturan, yaitu `PCS_TLS_MODE` di file pengaturan. Anda bisa berpindah cara kapan saja dengan mengubah satu baris itu.

---

## Bagian 3. Siapkan VPS (sekali saja)

### 3.1 Masuk ke VPS

Dari PowerShell di PC:

```
ssh admin@203.0.113.10
```

Ketik `yes` jika ditanya tentang sidik jari (fingerprint), lalu masukkan kata sandi atau kunci SSH Anda.

### 3.2 Perbarui sistem

```
sudo apt update && sudo apt upgrade -y
```

Perintah ini bisa berjalan beberapa menit. Jika ada pertanyaan tentang restart layanan, tekan Enter.

### 3.3 Buat user khusus untuk server

Server berjalan dengan user sendiri, bukan `root`. Ini membatasi kerusakan jika ada masalah.

```
sudo useradd --system --home /var/lib/pcserver --shell /usr/sbin/nologin pcserver
```

### 3.4 Buat folder

```
sudo mkdir -p /opt/pcserver /etc/pcserver /var/lib/pcserver/backups
sudo chown -R pcserver:pcserver /var/lib/pcserver
sudo chmod 0700 /var/lib/pcserver /var/lib/pcserver/backups
```

Keterangan: `/opt/pcserver` berisi program, `/etc/pcserver` berisi pengaturan, `/var/lib/pcserver` berisi data dan backup.

### 3.5 Atur firewall

Firewall menutup semua pintu kecuali yang diperlukan.

```
sudo apt install -y ufw
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw enable
```

Jika ditanya "Command may disrupt existing ssh connections", ketik `y` lalu Enter. Pastikan port 22 sudah diizinkan sebelum `ufw enable`, seperti pada perintah di atas.

Cek hasilnya:

```
sudo ufw status
```

Yang terlihat hanya port 22, 80, dan 443.

### 3.6 Arahkan domain ke VPS

Di tempat Anda mengurus DNS, buat satu catatan:

- **Tipe:** `A`
- **Nama:** `pc` (untuk `pc.example.com`)
- **Nilai:** `203.0.113.10` (alamat IP VPS Anda)

Tunggu beberapa menit. Cek dari PC di PowerShell:

```
nslookup pc.example.com
```

Hasilnya harus menampilkan `203.0.113.10`. Jika belum, tunggu lagi. Cara A tidak akan berhasil sebelum DNS benar.

---

## Bagian 4. Siapkan file di PC

Semua perintah di bagian ini dijalankan di PowerShell pada PC, di folder repositori proyek.

### 4.1 Buat file program untuk VPS

```
pwsh server\scripts\build.ps1
```

Hasilnya berupa file `server\dist\pcserver`. Ukurannya sekitar 15 sampai 20 MB. Skrip ini akan gagal jika ukurannya lebih dari 25 MB.

### 4.2 Salin file ke VPS

```
scp server\dist\pcserver admin@203.0.113.10:/home/admin/pcserver.new
scp -r server\deploy admin@203.0.113.10:/home/admin/
```

Perintah kedua menyalin folder `deploy` yang berisi file pengaturan dan skrip.

---

## Bagian 5. Pasang server di VPS

Kembali ke terminal SSH (`ssh admin@203.0.113.10`). Jalankan langkah berikut berurutan.

### 5.1 Pasang program

```
sudo install -m 0755 /home/admin/pcserver.new /opt/pcserver/pcserver
```

### 5.2 Buat file pengaturan

```
sudo cp /home/admin/deploy/pcserver.env.example /etc/pcserver/pcserver.env
sudo nano /etc/pcserver/pcserver.env
```

Editor `nano` terbuka. Lakukan ini:

1. Cari baris `PCS_DOMAIN=pc.example.com`, lalu ganti `pc.example.com` dengan domain Anda. Tekan `Ctrl+W` untuk mencari.
2. Untuk cara A, biarkan `PCS_TLS_MODE=autocert`.
3. Untuk cara B, ubah dua baris ini (panduan lengkap di Bagian 8):
   - `PCS_TLS_MODE=proxy`
   - `PCS_HTTPS_ADDR=127.0.0.1:8443`
4. Simpan dengan `Ctrl+O`, Enter, lalu keluar dengan `Ctrl+X`.

Lalu atur izin file agar hanya root dan server yang bisa membacanya:

```
sudo chown root:pcserver /etc/pcserver/pcserver.env
sudo chmod 0640 /etc/pcserver/pcserver.env
```

### 5.3 Pasang layanan otomatis

```
sudo cp /home/admin/deploy/pcserver.service /etc/systemd/system/pcserver.service
sudo systemctl daemon-reload
sudo systemctl enable --now pcserver
```

Layanan sekarang berjalan dan akan hidup lagi setelah VPS restart.

Cek statusnya:

```
systemctl status pcserver
```

Cari tulisan `active (running)`. Tekan `q` untuk keluar.

### 5.4 Pasang alat perintah

Alat ini dipakai untuk pairing, undangan passkey, dan backup manual.

```
sudo install -m 0755 /home/admin/deploy/pcserver-cli.sh /usr/local/bin/pcserver-cli
```

### 5.5 Periksa server hidup

Tunggu sekitar 10 detik (cara A mengambil sertifikat pertama kali), lalu ketik:

```
curl https://pc.example.com/healthz
```

Jawabannya harus `ok`. Jika tidak, lihat Bagian 11 (masalah umum).

---

## Bagian 6. Hubungkan PC ke VPS

### 6.1 Buat kode pairing

Di VPS:

```
sudo pcserver-cli pair --name "PC Rumah"
```

Layar menampilkan kode, misalnya `ABCD-1234`. Kode ini:

- berlaku **15 menit**;
- hanya bisa dipakai **sekali**;
- salah dimasukkan 5 kali akan dibatalkan.

### 6.2 Masukkan kode di PC

Buka aplikasi setup ParentalControl di PC (jalankan sebagai administrator), buka halaman **Status**, lalu cari kartu **VPS** dan tekan **Hubungkan**. Isi:

- **Alamat:** `https://pc.example.com`
- **Kode pairing:** kode dari langkah 6.1

Tekan **Hubungkan**. Status akan berubah menjadi terhubung.

Catatan: jika PC perlu dihubungkan ulang dengan VPS yang sama, gunakan `sudo pcserver-cli pair --name "PC Rumah" --replace`. Perintah ini membuat kunci baru dan memutus koneksi lama.

---

## Bagian 7. Daftarkan passkey admin pertama

Passkey adalah cara masuk tanpa kata sandi, memakai sidik jari atau Windows Hello. Passkey lebih aman daripada kata sandi.

### 7.1 Buat undangan

Di VPS:

```
sudo pcserver-cli admin-invite
```

Layar menampilkan satu alamat, misalnya `https://pc.example.com/enroll#...`. Alamat ini:

- berlaku **10 menit**;
- hanya bisa dibuka **sekali**;
- **jangan dibagikan** kepada siapa pun.

### 7.2 Daftarkan passkey

1. Buka alamat itu di HP atau di PC yang akan dipakai untuk masuk.
2. Ikuti langkahnya: sentuh sensor sidik jari atau pakai Windows Hello.
3. Setelah berhasil, halaman akan memberi tahu bahwa passkey tersimpan.

Buat passkey di **lebih dari satu perangkat** (misalnya HP dan PC). Jika HP hilang, Anda masih bisa masuk. Ulangi langkah 7.1 untuk setiap perangkat baru.

### 7.3 Masuk

Buka `https://pc.example.com` di browser. Pilih **Masuk dengan passkey**. Centang **Ingat perangkat ini** jika perangkat itu milik Anda sendiri. Dengan itu Anda tetap masuk selama 30 hari. Tanpa centang, masuk berlaku 12 jam.

---

## Bagian 8. Cara B: di belakang Caddy atau nginx

Pakai bagian ini hanya jika Bagian 2 menunjukkan port 80 atau 443 sudah dipakai.

Dalam cara ini, server tidak lagi membuka port 443 sendiri. Ia hanya mendengarkan di `127.0.0.1:8443`, yaitu alamat yang hanya bisa dicapai dari VPS itu sendiri. Caddy atau nginx yang menerima koneksi dari internet, mengurus HTTPS, lalu meneruskannya ke server.

### 8.1 Atur pengaturan server

Di `/etc/pcserver/pcserver.env`, pastikan dua baris ini:

```
PCS_TLS_MODE=proxy
PCS_HTTPS_ADDR=127.0.0.1:8443
```

Port 8443 tidak perlu dibuka di `ufw`. Jangan tambahkan aturan `ufw` untuk 8443.

### 8.2 Pilihan 1: Caddy

Jika belum ada Caddy, pasang dulu:

```
sudo apt install -y caddy
```

Edit berkas Caddy:

```
sudo nano /etc/caddy/Caddyfile
```

Tambahkan blok ini (ganti `pc.example.com` dengan domain Anda):

```
pc.example.com {
	reverse_proxy 127.0.0.1:8443
}
```

Caddy sendiri mengurus sertifikat dan mengarahkan HTTP ke HTTPS. Jika VPS sudah punya situs Caddy lain, tambahkan blok ini di bawah blok yang sudah ada. Jangan hapus blok lain.

Cek isi berkas, lalu muat ulang:

```
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
```

### 8.3 Pilihan 2: nginx

Jika VPS memakai nginx, tambahkan blok ini di berkas konfigurasi situs Anda (misalnya `/etc/nginx/sites-available/pc`). Ganti `pc.example.com` dan lokasi sertifikat dengan milik Anda:

```
server {
    listen 80;
    server_name pc.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    server_name pc.example.com;

    # Sertifikat HTTPS Anda. Sesuaikan dengan lokasi sertifikat di VPS Anda.
    ssl_certificate     /etc/letsencrypt/live/pc.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/pc.example.com/privkey.pem;

    client_max_body_size 4m;

    location / {
        proxy_pass http://127.0.0.1:8443;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 90s;
    }
}
```

Aktifkan dan muat ulang:

```
sudo nginx -t
sudo systemctl reload nginx
```

Jika `nginx -t` menampilkan `successful`, konfigurasinya benar.

Catatan: `proxy_set_header Host $host;` wajib ada. Tanpanya, pemeriksaan asal (origin check) akan menolak masuk.

### 8.4 Jalankan ulang server

```
sudo systemctl restart pcserver
curl https://pc.example.com/healthz
```

Jawabannya harus `ok`.

### 8.5 Hal yang perlu diketahui di cara B

- Server membaca alamat asli pengunjung dari header `X-Forwarded-For` hanya jika koneksi datang dari proxy tepercaya. Secara default itu hanya `127.0.0.1`; ubah dengan `PCS_TRUSTED_PROXIES` (daftar CIDR) bila proxy Anda ada di alamat lain. Jadi batas percobaan masuk per alamat IP tetap bekerja.
- Jangan ubah `127.0.0.1:8443` menjadi `:8443`. Itu akan membuka server langsung ke internet tanpa HTTPS.
- Untuk kembali ke cara A, hentikan Caddy atau nginx, lalu ubah `PCS_TLS_MODE=autocert` dan `PCS_HTTPS_ADDR=:443`. Jalankan `sudo systemctl restart pcserver`.

---

## Bagian 9. Keamanan VPS

Kerjakan langkah ini setelah server berjalan.

1. **Masuk dengan kunci SSH saja.** Buat kunci di PC (`ssh-keygen`), salin dengan `ssh-copy-id`, lalu tes login dengan kunci. Setelah berhasil, matikan login dengan kata sandi:

   ```
   sudo nano /etc/ssh/sshd_config.d/50-nonpassword.conf
   ```

   Isi satu baris: `PasswordAuthentication no`. Simpan, lalu jalankan `sudo systemctl restart ssh`.
   **Penting:** buka satu jendela SSH kedua dan pastikan masih bisa masuk sebelum menutup jendela pertama.

2. **Pembaruan keamanan otomatis:**

   ```
   sudo apt install -y unattended-upgrades
   sudo dpkg-reconfigure -plow unattended-upgrades
   ```

   Pilih **Yes** saat ditanya.

3. **Jangan pasang layanan lain** di VPS ini. Semakin sedikit layanan, semakin sedikit celah.

4. **Jangan bagikan** isi `/etc/pcserver/pcserver.env`, kode pairing, atau alamat undangan.

5. **Jangan ubah `PCS_DOMAIN`** setelah passkey dibuat. Passkey terikat pada domain itu.

---

## Bagian 10. Log, backup, dan pemulihan

### 10.1 Melihat log

Lihat 100 baris terakhir:

```
sudo journalctl -u pcserver -n 100 --no-pager
```

Ikuti log secara langsung (tekan `Ctrl+C` untuk berhenti):

```
sudo journalctl -u pcserver -f
```

Log tidak menampilkan kata sandi, kunci, atau isi kode pairing.

### 10.2 Backup otomatis

Setiap hari pukul **03:10** waktu server, server membuat salinan database di:

```
/var/lib/pcserver/backups/
```

Nama filenya seperti `pcserver-20261212.db`. Server menyimpan **7 salinan terakhir** (diatur oleh `PCS_BACKUP_KEEP` di file pengaturan). Cek daftarnya:

```
sudo ls -la /var/lib/pcserver/backups/
```

### 10.3 Backup manual

Untuk membuat salinan sekarang juga:

```
sudo pcserver-cli backup --out /var/lib/pcserver/backups/manual-hari-ini.db
```

File manual tidak dihapus oleh server. Hapus sendiri jika sudah tidak perlu.

### 10.4 Salinan di luar VPS (sangat disarankan)

Backup di VPS yang sama tidak menolong jika disk VPS rusak atau VPS dihapus. Simpan satu salinan juga di luar VPS.

**Cara 1: scp dari PC.** Di VPS, salin salinan terbaru ke folder milik user `admin`:

```
sudo cp "$(ls -t /var/lib/pcserver/backups/pcserver-*.db | head -1)" /home/admin/salinan-terbaru.db
sudo chown admin:admin /home/admin/salinan-terbaru.db
```

Di PC (PowerShell), unduh salinan itu. Buat dulu folder `C:\Backup\pcserver` jika belum ada:

```
scp admin@203.0.113.10:/home/admin/salinan-terbaru.db C:\Backup\pcserver\pcserver-terbaru.db
```

Hapus `/home/admin/salinan-terbaru.db` di VPS setelah diunduh:

```
rm /home/admin/salinan-terbaru.db
```

**Cara 2: rclone.** Pasang rclone di VPS dan atur remote satu kali sebagai root (`sudo rclone config`). Nama remote di bawah adalah contoh; ganti `namaremote` dengan nama yang Anda buat:

```
sudo rclone copy /var/lib/pcserver/backups namaremote:pcserver-backup
```

Jadwalkan perintah ini dengan `sudo crontab -e` jika ingin otomatis. Gunakan `copy`, bukan `sync`, agar salinan di tempat lain tidak ikut terhapus saat VPS bermasalah.

### 10.5 Memulihkan dari backup

Gunakan ini jika database rusak atau Anda ingin kembali ke keadaan sebelumnya.

```
sudo systemctl stop pcserver
sudo cp /var/lib/pcserver/backups/pcserver-20261212.db /var/lib/pcserver/pcserver.db
sudo rm -f /var/lib/pcserver/pcserver.db-wal /var/lib/pcserver/pcserver.db-shm
sudo chown pcserver:pcserver /var/lib/pcserver/pcserver.db
sudo systemctl start pcserver
```

Ganti `pcserver-20261212.db` dengan nama salinan yang ingin dipulihkan. Setelah pemulihan:

- passkey dan HP yang tertaut sampai tanggal backup akan kembali;
- passkey atau HP yang ditambahkan setelah tanggal itu perlu didaftarkan ulang;
- data keluarga ada di PC, jadi tidak ikut hilang.

Jika seluruh VPS hilang dan Anda mulai dari nol, cukup ulangi Bagian 3 sampai 7. Anda akan kehilangan passkey dan HP yang tertaut, tetapi tidak data anak.

---

## Bagian 11. Memperbarui server

Lakukan ini setiap kali ada versi baru.

1. Di PC, buat file program baru (Bagian 4.1), lalu salin ke VPS:

   ```
   scp server\dist\pcserver admin@203.0.113.10:/home/admin/pcserver.new
   ```

2. Jika folder `deploy` ikut berubah, salin juga:

   ```
   scp -r server\deploy admin@203.0.113.10:/home/admin/
   ```

3. Di VPS, jalankan skrip pembaruan:

   ```
   sudo /home/admin/deploy/update.sh /home/admin/pcserver.new
   ```

Skrip ini:

1. membuat backup database sebelum apa pun berubah;
2. menyimpan program lama sebagai `pcserver.prev`;
3. memasang program baru dan me-restart layanan;
4. memeriksa `https://pc.example.com/healthz`.

Jika pemeriksaan gagal, skrip **kembali ke versi lama** secara otomatis. Baca tulisan di layar. Jika tertulis `Update finished`, pembaruan berhasil.

---

## Bagian 12. Masalah umum

| Gejala | Penyebab yang paling mungkin | Yang dilakukan |
|---|---|---|
| `curl` menampilkan `certificate` atau `acme` error | DNS belum mengarah ke VPS, atau port 80 tertutup | Ulangi Bagian 3.6, cek `sudo ufw status`, lalu `sudo systemctl restart pcserver` |
| Layanan tidak mau berjalan | Pengaturan salah | `sudo journalctl -u pcserver -n 50 --no-pager` dan cari kata `error` |
| Port 443 sudah dipakai | Ada layanan lain | `sudo ss -ltnp \| grep :443`, lalu ikuti Bagian 8 |
| Passkey tidak mau didaftarkan | Halaman dibuka lewat alamat IP, bukan domain | Buka lewat `https://pc.example.com` |
| Undangan sudah tidak berlaku | Lewat 10 menit atau sudah dipakai | Buat undangan baru dengan `sudo pcserver-cli admin-invite` |
| Kode pairing ditolak | Lewat 15 menit, sudah dipakai, atau salah 5 kali | Buat kode baru dengan `sudo pcserver-cli pair --name "PC Rumah"` |
| PC tidak terhubung ke VPS | Layanan VPS mati, atau PC sedang tidak online | Cek `systemctl status pcserver` dan koneksi internet PC |
| Ingin mencabut semua sesi admin | Ada yang mencurigakan | `sudo pcserver-cli sessions revoke --all`, lalu daftar ulang passkey |

---

## Bagian 13. Daftar cek (checklist) sebelum dipakai

Centang satu per satu:

- [ ] `https://pc.example.com/healthz` menampilkan `ok`.
- [ ] `sudo ufw status` hanya menampilkan 22, 80, dan 443.
- [ ] Login SSH hanya dengan kunci (Bagian 9).
- [ ] Passkey sudah didaftarkan di dua perangkat.
- [ ] PC sudah terhubung dan statusnya terlihat di aplikasi.
- [ ] Backup pertama sudah ada di `/var/lib/pcserver/backups/`.
- [ ] Satu salinan backup sudah disimpan di luar VPS (Bagian 10.4).
- [ ] Anda sudah mencoba satu kali pemulihan di tempat percobaan, atau minimal sudah membaca Bagian 10.5.
