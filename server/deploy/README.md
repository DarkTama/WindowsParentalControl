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

- Server membaca alamat asli pengunjung dari header `X-Forwarded-For` hanya jika koneksi datang dari `127.0.0.1`. Jadi batas percobaan masuk per alamat IP tetap bekerja.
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
