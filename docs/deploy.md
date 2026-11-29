# Deploy ke server Linux

Panduan ini menjalankan Swagger Hub di server Linux (Ubuntu/Debian) di belakang **nginx yang sudah
terpasang** dengan **sertifikat SSL yang sudah ada** untuk `swagger-hub.example.com`. Langkah dimulai
dari clone project.

Hasil akhirnya:

```
browser --(https)--> nginx :443 --(http)--> swagger-hub 127.0.0.1:8080 --> PostgreSQL
```

Aplikasi berjalan sebagai service systemd dengan user khusus tanpa hak login, dan hanya bisa
dijangkau lewat nginx.

---

## 0. Prasyarat

Yang harus sudah ada di server:

| Kebutuhan | Cek dengan |
|---|---|
| nginx aktif | `systemctl status nginx` |
| Sertifikat SSL untuk `swagger-hub.example.com` | `sudo ls /etc/letsencrypt/live/swagger-hub.example.com/` (sesuaikan bila lokasinya lain) |
| DNS `swagger-hub.example.com` mengarah ke server ini | `dig +short swagger-hub.example.com` |
| PostgreSQL 14+ yang bisa dijangkau dari server | `psql "postgres://USER:PASS@HOST:5432/swagger_hub" -c 'select 1'` |
| Go **1.26.4** atau lebih baru | `go version` |
| `git`, `make`, `curl`, `openssl` | `git --version && make --version && curl --version && openssl version` |

Bila Go belum ada atau versinya lebih lama:

```sh
curl -fsSLO https://go.dev/dl/go1.26.4.linux-amd64.tar.gz
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.26.4.linux-amd64.tar.gz
echo 'export PATH=$PATH:/usr/local/go/bin' | sudo tee /etc/profile.d/go.sh
source /etc/profile.d/go.sh && go version
```

Bila `make`/`git` belum ada: `sudo apt-get install -y git make curl openssl`.

> Database dan user database dibuat lebih dulu (mis. database `swagger_hub`). User tersebut cukup
> butuh hak membuat tabel di schema default-nya; migrasi dijalankan otomatis oleh aplikasi.

---

## 1. Buat user service

Aplikasi berjalan sebagai user sistem `swaggerhub` yang tidak bisa login dan tidak punya home.

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin swaggerhub
```

## 2. Clone project

```sh
sudo mkdir -p /opt/swagger-hub
sudo chown "$USER":"$USER" /opt/swagger-hub
git clone https://github.com/Qomaindo/swagger-hub.git /opt/swagger-hub
cd /opt/swagger-hub
```

> Bila repo private, clone memakai deploy key (SSH, read-only) atau personal access token. Jangan
> simpan token di URL remote secara permanen.

## 3. Konfigurasi `.env`

```sh
cp .env.example .env
```

Buat nilai rahasia (jalankan, lalu salin hasilnya ke `.env`; jangan simpan di tempat lain):

```sh
openssl rand -hex 32      # untuk JWT_SECRET
openssl rand -base64 18   # untuk SEED_ADMIN_PASSWORD
```

Isi `.env` (edit dengan `nano .env`):

```dotenv
DATABASE_URL=postgres://USER:PASSWORD@HOST:5432/swagger_hub?sslmode=require
TEST_DATABASE_URL=

JWT_SECRET=<hasil openssl rand -hex 32>

APP_ENV=production
PORT=8080

# nginx berjalan di server yang sama
TRUSTED_PROXIES=127.0.0.1

# Alamat publik untuk link share response
PUBLIC_BASE_URL=https://swagger-hub.example.com

PROXY_TIMEOUT=30s
PROXY_ALLOW_PRIVATE=false
PROXY_RATE_LIMIT=120

# Opsional: lupa password lewat email. Kosongkan SMTP_HOST bila tidak ada SMTP.
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_TLS=starttls
SMTP_USERNAME=<akun pengirim>
SMTP_PASSWORD=<app password akun pengirim>
SMTP_FROM="Swagger Hub <no-reply@example.com>"

SEED_ADMIN_PASSWORD=<hasil openssl rand -base64 18>
```

Penjelasan nilai yang penting untuk produksi:

- **`APP_ENV=production`**: cookie sesi diberi flag `Secure` (hanya lewat HTTPS), Gin mode release,
  template dan file statis dipakai dari dalam binary.
- **`TRUSTED_PROXIES=127.0.0.1`**: **wajib** di belakang nginx. Tanpa ini semua pengunjung terlihat
  sebagai `127.0.0.1`, sehingga batas login (5 percobaan/menit per IP) terbagi untuk seluruh tim:
  siapa pun bisa mengunci login semua orang dengan beberapa percobaan salah. Dengan nilai ini,
  alamat asli dibaca dari `X-Forwarded-For` yang dipasang nginx, dan header palsu dari klien tidak
  bisa menggantinya.
- **`PUBLIC_BASE_URL=https://swagger-hub.example.com`**: alamat untuk link share response (tombol
  **Share** di Try It Out, hasilnya `https://swagger-hub.example.com/s/<token>`). Link dibuka tanpa
  login, hanya berisi salinan satu response (read-only), dan berakhir sesuai masa berlaku yang
  dipilih. Tanpa nilai ini, link share hanya bisa dibuat lewat plugin ngrok.
- **`PROXY_ALLOW_PRIVATE=false`**: fitur Try It Out mengirim request dari server. Dengan `false`,
  pengguna tidak bisa memakainya untuk menjangkau `localhost` atau jaringan internal (`10.x`,
  `172.16-31.x`, `192.168.x`) dari server ini. Ubah ke `true` **hanya** bila tim memang perlu
  mencoba API internal lewat Swagger Hub, dan pahami risikonya (lihat README, bagian Try It Out).
- **`PROXY_RATE_LIMIT=120`**: batas request Try It Out per user per menit. Melindungi server agar
  tidak dipakai membanjiri API lain lewat skrip. `0` mematikan batasnya.
- **`SMTP_*`** (opsional): mengaktifkan link **Forgot password?** di halaman login. User memasukkan
  email, lalu menerima link (berlaku 30 menit, sekali pakai) untuk membuat password baru. Setelah
  reset, semua sesi login user itu di perangkat lain otomatis keluar. Butuh `PUBLIC_BASE_URL`,
  karena link di email mengarah ke alamat itu. Untuk Gmail/Google Workspace pakai *App Password*,
  bukan password akun. Tanpa SMTP, reset password tetap lewat admin di halaman User List.
- **`sslmode=require`**: untuk database di host lain. Bila PostgreSQL di server yang sama dan
  hanya mendengarkan `localhost`, `sslmode=disable` dapat diterima.

Kunci file `.env` agar hanya bisa dibaca root dan service:

```sh
sudo chown root:swaggerhub .env
sudo chmod 640 .env
```

## 4. Build

CSS harus dibuat **sebelum** `go build`, karena binary menyertakan isi `web/static` saat build.

```sh
make tailwind css   # unduh Tailwind CLI ke bin/, lalu buat web/static/css/app.css
make build          # menghasilkan bin/swagger-hub
ls -lh bin/swagger-hub
```

## 5. Migrasi database dan akun awal

Jalankan sekali secara manual supaya error koneksi/izin terlihat jelas sebelum memasang service:

```sh
sudo -u swaggerhub ./bin/swagger-hub -seed
```

Perintah ini menerapkan migrasi lalu, bila tabel `users` masih kosong, membuat tiga akun dan tiga
project contoh, kemudian keluar. Ketiga akun memakai `SEED_ADMIN_PASSWORD`:

| Akun | Role |
|---|---|
| `admin@swaggerhub.local` | Admin |
| `dev@swaggerhub.local` | Developer |
| `viewer@swaggerhub.local` | Viewer |

Akun dan project contoh ini dirapikan di langkah 9.

## 6. Service systemd

Buat `/etc/systemd/system/swagger-hub.service`:

```sh
sudo tee /etc/systemd/system/swagger-hub.service > /dev/null <<'EOF'
[Unit]
Description=Swagger Hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=swaggerhub
Group=swaggerhub
# .env dibaca dari working directory
WorkingDirectory=/opt/swagger-hub
ExecStart=/opt/swagger-hub/bin/swagger-hub
Restart=on-failure
RestartSec=5
TimeoutStopSec=20

# Hardening: aplikasi tidak menulis file apa pun ke disk
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
RestrictNamespaces=true
LockPersonality=true
CapabilityBoundingSet=
AmbientCapabilities=

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable --now swagger-hub
sudo systemctl status swagger-hub --no-pager
curl -s http://127.0.0.1:8080/healthz   # harus: {"database":"ok","ok":true}
```

Log aplikasi: `journalctl -u swagger-hub -f`

## 7. nginx

Buat `/etc/nginx/sites-available/swagger-hub.example.com`. **Sesuaikan dua baris `ssl_certificate`**
dengan lokasi sertifikat yang sudah ada. Bila sudah ada server block untuk domain ini (mis. buatan
certbot), ganti isinya dengan blok di bawah, jangan membuat duplikat.

```nginx
# Redirect HTTP ke HTTPS
server {
    listen 80;
    listen [::]:80;
    server_name swagger-hub.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    server_name swagger-hub.example.com;

    ssl_certificate     /etc/letsencrypt/live/swagger-hub.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/swagger-hub.example.com/privkey.pem;
    # Bila sertifikat dari certbot, aktifkan juga:
    # include /etc/letsencrypt/options-ssl-nginx.conf;
    # ssl_dhparam /etc/letsencrypt/ssl-dhparams.pem;

    # Browser hanya memakai HTTPS untuk domain ini selama 1 tahun.
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;

    # Import dokumen dibatasi 25 MB oleh aplikasi; beri sedikit ruang untuk overhead multipart.
    client_max_body_size 26m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;

        proxy_set_header Host              $host;
        proxy_set_header X-Real-IP         $remote_addr;
        # Menambahkan alamat klien asli di ujung kanan; aplikasi membaca dari kanan.
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # Try It Out bisa menunggu hingga PROXY_TIMEOUT (30s); beri margin.
        proxy_read_timeout 60s;
        proxy_send_timeout 60s;
    }
}
```

Header keamanan lain (Content-Security-Policy, `X-Content-Type-Options`, dll.) sudah dikirim oleh aplikasi;
jangan ditambahkan lagi di nginx agar tidak dobel.

Aktifkan dan muat ulang:

```sh
sudo ln -s /etc/nginx/sites-available/swagger-hub.example.com /etc/nginx/sites-enabled/
sudo nginx -t
sudo systemctl reload nginx
```

## 8. Tutup port 8080 dari luar

Aplikasi mendengarkan port 8080 di semua interface. Pastikan port itu **tidak** bisa dijangkau dari
internet, supaya semua akses lewat HTTPS di nginx.

Dengan `ufw`:

```sh
sudo ufw status
# Bila aktif, pastikan hanya SSH, 80 dan 443 yang dibuka:
sudo ufw allow OpenSSH
sudo ufw allow 'Nginx Full'
sudo ufw deny 8080/tcp
```

Bila memakai firewall cloud (security group), jangan buka port 8080. Uji dari komputer lain:

```sh
curl -m 5 http://IP_SERVER:8080/healthz   # harus gagal / timeout
```

## 9. Verifikasi dan rapikan data awal

1. Cek dari komputer lain:

   ```sh
   curl -sI https://swagger-hub.example.com/login | grep -iE 'HTTP/|strict-transport|content-security'
   curl -s  https://swagger-hub.example.com/healthz
   curl -sI http://swagger-hub.example.com/ | grep -i location   # harus redirect ke https
   ```

2. Buka `https://swagger-hub.example.com`, login sebagai `admin@swaggerhub.local` dengan
   `SEED_ADMIN_PASSWORD`.
3. **Setting Profile**: ganti nama, email (ke email admin sungguhan) dan password admin.
4. **User List**: ubah status `dev@swaggerhub.local` dan `viewer@swaggerhub.local` menjadi
   **Inactive** (password mereka sama dengan password awal admin), lalu tambahkan akun tim yang asli.
5. **Project List**: hapus tiga project contoh (Core Payment API, User Auth Service, Inventory
   Service) bila tidak dipakai.
6. Pastikan IP asli tercatat (bukan `127.0.0.1`) setelah membuka beberapa halaman:

   ```sh
   journalctl -u swagger-hub -n 20 --no-pager | grep -o 'ip=[^ ]*'
   ```

   Bila semua `ip=127.0.0.1`, cek `TRUSTED_PROXIES` di `.env` lalu `sudo systemctl restart swagger-hub`.

7. Coba link share: buka sebuah project, jalankan **Try It Out**, klik **Share** pada response, buat
   link, lalu buka link itu di jendela private/incognito. Halaman harus tampil tanpa login, dengan
   header seperti `Authorization` dan nilai secret tertulis `[hidden]`. Cabut link di halaman
   **Plugin** (bagian *Shared response links*) dan pastikan link itu sekarang "not available".

### Opsional: plugin ngrok di server

Di server dengan domain sendiri, link share cukup memakai `PUBLIC_BASE_URL`. Ini lebih aman karena
lalu lintas tetap lewat nginx dan server Anda. Plugin ngrok tetap bisa dipakai bila perlu: admin
membuka **Plugin**, mengisi *Authtoken* dari dashboard.ngrok.com (dan *Reserved domain* bila punya),
lalu **Save & connect**. Tunnel ngrok hanya melayani link `/s/<token>` dan file statis halamannya;
login, API dan halaman lain menjawab 404 lewat tunnel. Service perlu akses keluar (HTTPS) ke ngrok.

Authtoken disimpan terenkripsi dengan kunci turunan `JWT_SECRET`. Bila `JWT_SECRET` diganti, isi
ulang authtoken di halaman Plugin.

---

## Update ke versi baru

```sh
cd /opt/swagger-hub
git pull --ff-only
make css build
sudo systemctl restart swagger-hub
sudo systemctl status swagger-hub --no-pager
curl -s http://127.0.0.1:8080/healthz
```

Migrasi baru diterapkan otomatis saat service start. Migrasi hanya maju; **backup database sebelum
update** bila rilis membawa migrasi baru (folder `migrations/`):

```sh
pg_dump "$DATABASE_URL" -Fc -f ~/swagger_hub-$(date +%F).dump
```

Rollback kode: `git checkout <commit-sebelumnya>`, `make css build`, restart. Bila migrasi sudah
berjalan, pulihkan juga database dari backup (`pg_restore`).

## Troubleshooting

| Gejala | Penyebab umum |
|---|---|
| Service gagal start, log `invalid configuration` | Nilai di `.env` salah; pesan error menyebut variabelnya |
| Log `reading .env: permission denied` | Jalankan `sudo chown root:swaggerhub .env && sudo chmod 640 .env` |
| Gagal konek database | `DATABASE_URL`, firewall database, atau `sslmode` tidak cocok dengan server database |
| `502 Bad Gateway` dari nginx | Service mati: `systemctl status swagger-hub`, `journalctl -u swagger-hub -n 50` |
| `413 Request Entity Too Large` saat import | `client_max_body_size` di nginx terlalu kecil |
| Login diterima tapi selalu kembali ke halaman login | Cookie `Secure` hanya dikirim lewat HTTPS: akses lewat `https://swagger-hub.example.com`, bukan `http://IP:8080` |
| Banyak user sekaligus mendapat "Too many login attempts" | `TRUSTED_PROXIES` belum diisi `127.0.0.1` |
| Tombol Share menampilkan "No public address for share links yet" | `PUBLIC_BASE_URL` belum diisi (isi lalu restart service), atau plugin ngrok belum tersambung |
| Link share lewat ngrok tidak bisa dibuka | Tunnel terputus, atau alamat ngrok berganti (akun tanpa reserved domain). Cek status di halaman **Plugin** |
| `/healthz` menjawab 503 `{"database":"unreachable","ok":false}` | Server jalan tapi database tidak bisa dihubungi; detail error ada di `journalctl -u swagger-hub` |
| Link "Forgot password?" tidak muncul di halaman login | `SMTP_HOST` atau `PUBLIC_BASE_URL` belum diisi; cek log saat start |
| Email reset tidak sampai | Cek `journalctl -u swagger-hub -g "password reset"`: error SMTP (login, STARTTLS, port) tercatat di sana. Cek juga folder spam |
| Tampilan tanpa style | `make css` tidak dijalankan sebelum `make build`; ulangi langkah 4 lalu restart |
