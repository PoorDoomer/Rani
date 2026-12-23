# Rani Production Deployment Runbook

Target: **https://rani.bnadm.com** on a single Debian 13 (trixie) VPS using a native systemd service, PostgreSQL 17, and the host's existing Caddy reverse proxy.

```text
Internet ──HTTPS (80/443)──▶ Caddy (host, automatic TLS, access log discarded)
                                 │ reverse_proxy 127.0.0.1:8088
                                 ▼
                     rani.service (systemd, user rani)
                       ├─ binary:   /opt/rani/bin/rani
                       ├─ web:      /opt/rani/web/{static,templates}
                       ├─ state:    /var/lib/rani (uploads / media)
                       └─ env:      /etc/rani/rani.env (root-only, 0600)
                                 │
                                 ▼
                     PostgreSQL 17 (127.0.0.1:5432, db rani, user rani)
```

> Never commit `/etc/rani/rani.env`, private keys, or real server IPs to the repository. `deploy/compose/` and `Dockerfile` remain available as an optional containerized alternative, but the production VPS runs the native systemd layout above.

---

## 1. DNS (Namecheap)

In **Namecheap → Domain List → bnadm.com → Manage → Advanced DNS**, add/verify:

| Type | Host | Value | TTL |
| :--- | :--- | :--- | :--- |
| A Record | `rani` | VPS public IPv4 | Automatic |
| AAAA Record | `rani` | VPS public IPv6 | Automatic |

Ensure BasicDNS is active, no conflicting `rani` CNAME/redirect exists, and any CAA record permits `letsencrypt.org` / `pki.goog`. Caddy issues and renews the certificate automatically once DNS resolves to the VPS.

## 2. VPS prerequisites (Debian 13)

```bash
apt-get update
apt-get install -y postgresql postgresql-client curl openssl
command -v caddy || apt-get install -y caddy
systemctl enable --now postgresql caddy
```

- Firewall: allow TCP 22, 80, 443 (PostgreSQL stays bound to `127.0.0.1`).
- Existing sites on the same host (e.g. `identity.bnadm.com`, `mochi.bnadm.com`) must not be modified when adding Rani.

Create the database role and database (use a random password; keep it in `/etc/rani/rani.env` only):

```bash
runuser -u postgres -- psql -c "CREATE ROLE rani LOGIN PASSWORD '<RANI_DB_PASSWORD>';"
runuser -u postgres -- createdb -O rani rani
```

## 3. System user, directories, environment

```bash
useradd --system --no-create-home --home-dir /opt/rani --shell /usr/sbin/nologin rani
mkdir -p /opt/rani /var/lib/rani /etc/rani
chown -R rani:rani /var/lib/rani && chmod 700 /var/lib/rani
chmod 700 /etc/rani
```

Create `/etc/rani/rani.env` from `.env.example` (mode `0600`, owned by root) with at minimum:

```dotenv
RANI_ENV=production
RANI_LISTEN_ADDR=127.0.0.1:8088
RANI_BASE_URL=https://rani.bnadm.com
RANI_DRIVER=postgres
RANI_DATABASE_URL=postgres://rani:<RANI_DB_PASSWORD>@127.0.0.1:5432/rani?sslmode=disable
RANI_AUTO_MIGRATE=true
RANI_DATA_DIR=/var/lib/rani
RANI_STATIC_DIR=/opt/rani/web/static
RANI_TEMPLATES_DIR=/opt/rani/web/templates
RANI_MEDIA_MAX_BYTES=8388608
# One independent random secret per RANI_*_SECRET variable (openssl rand -hex 32)
# OIDC (optional member login; anonymous posting never depends on it)
RANI_OIDC_ISSUER=https://identity.bnadm.com/api/auth
RANI_OIDC_CLIENT_ID=<client_id>
RANI_OIDC_CLIENT_SECRET=<client_secret>
RANI_OIDC_REDIRECT_URI=https://rani.bnadm.com/auth/member/callback
RANI_OIDC_SCOPES="openid profile email"
```

> `RANI_OIDC_SCOPES` contains spaces; when sourcing this file in a shell use a `while read` loop rather than `. /etc/rani/rani.env`. systemd reads it natively.

The schema is embedded in the binary and applied on startup when `RANI_AUTO_MIGRATE=true`; it seeds the default boards (`dahk`, `memes`, `kouzina`, `safar`, `fann`, `ashab`, `akhra`, `b`).

## 4. Systemd service

Install `deploy/rani.service`:

```bash
install -m 644 deploy/rani.service /etc/systemd/system/rani.service
systemctl daemon-reload
systemctl enable --now rani
systemctl status rani --no-pager
curl -fsS http://127.0.0.1:8088/healthz
```

Security hardening in the unit: dedicated unprivileged `rani` user, `ProtectSystem=strict`, `ProtectHome=true`, `PrivateTmp=true`, `NoNewPrivileges=true`, `ReadWritePaths=/var/lib/rani`, restricted address families and kernel tunables.

## 5. Caddy for rani.bnadm.com

Add a site block (see `deploy/Caddyfile.rani`) to the host Caddyfile **without replacing existing site blocks**, and add a redirect inside the existing `:80` catch-all block:

```caddyfile
:80 {
    # existing @mochi / @identity redirects ...
    @rani host rani.bnadm.com
    redir @rani https://rani.bnadm.com{uri} 308
    respond "Misdirected request" 421
}

rani.bnadm.com {
    encode zstd gzip
    request_body { max_size 12MB }
    header {
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
        X-Content-Type-Options "nosniff"
        Referrer-Policy "no-referrer"
        Permissions-Policy "camera=(), microphone=(), geolocation=(), payment=()"
        -Server
    }
    reverse_proxy 127.0.0.1:8088 {
        transport http { dial_timeout 5s; response_header_timeout 120s }
        header_up X-Real-IP {remote_host}
        header_up X-Forwarded-Proto https
    }
    log { output discard }
}
```

Validate and reload without downtime:

```bash
cp -a /etc/caddy/Caddyfile /etc/caddy/Caddyfile.bak-$(date +%s)
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
systemctl reload caddy
curl -fsS https://rani.bnadm.com/healthz
```

If the host's Caddy is containerized or managed elsewhere, add the same blocks to that configuration instead.

## 6. GitHub Actions deployment

Workflow: `.github/workflows/deploy.yml` (push to `main` or manual dispatch).

1. Runs `go vet`, `go test`, builds static Linux amd64 binaries (`rani`, `ranictl`), and packages `bin/` + `web/`.
2. Uploads the archive over SSH (scp) using the `VPS_*` secrets.
3. Remote script extracts to `/opt/rani.new`, swaps atomic `/opt/rani` (previous kept at `/opt/rani.prev` for rollback), preserves `/etc/rani/rani.env` and `/var/lib/rani`, restarts `rani.service`, waits for local `/healthz` and public HTTPS `/healthz`.

Repository secrets (**Settings → Secrets and variables → Actions**):

| Secret | Required | Description |
| :--- | :---: | :--- |
| `VPS_HOST` | yes | VPS IPv4 / hostname |
| `VPS_USER` | yes | SSH user (deploy key is authorized for `root`) |
| `VPS_PORT` | no | SSH port (default `22`) |
| `VPS_SSH_KEY` | yes | Private ed25519 deploy key |
| `VPS_KNOWN_HOSTS` | recommended | `ssh-keyscan -H <VPS_HOST>` line (fallback: live scan) |

`VPS_KNOWN_HOSTS` pins the VPS host key. Rotate the deploy key by generating a new ed25519 key, appending its public key to `/root/.ssh/authorized_keys`, updating `VPS_SSH_KEY`, and removing the old key.

## 7. Staff accounts

Never store staff passwords/TOTP secrets in the repo or environment files.

```bash
# Load env safely (handles spaces in RANI_OIDC_SCOPES)
while IFS='=' read -r k v; do case "$k" in ''|\#*) continue;; esac; export "$k=$v"; done < <(grep -v '^#' /etc/rani/rani.env)

RANI_STAFF_PASSWORD='<strong-password>' \
  /opt/rani/bin/ranictl staff create --username <name> --role admin

# Other useful commands
/opt/rani/bin/ranictl migrate
RANI_PASS_ISSUE_SECRET=... /opt/rani/bin/ranictl pass issue --url https://rani.bnadm.com --count 10
```

Roles: `janitor`, `mod`, `gmod`, `admin`. Staff sign in at `https://rani.bnadm.com/staff/login` with username, password, and TOTP code; moderation runs from `/staff/queue` and actions are recorded in the public `/modlog`.

## 8. identity-desu OIDC client

`identity-desu` (`/opt/identity-desu` on the same VPS) serves OIDC at `https://identity.bnadm.com/api/auth`.

Rani's client is registered in the `oauthClient` table of `/var/lib/identity-desu/identity.sqlite` with:

- Name: `Rani`
- Redirect URI: `https://rani.bnadm.com/auth/member/callback`
- Post-logout URI: `https://rani.bnadm.com/`
- Scopes: `openid profile email` (plus `offline_access`)
- Grant types: `authorization_code`, `refresh_token`
- Token auth method: `client_secret_basic`
- Application type: `web`

The credentials are written directly into `/etc/rani/rani.env` (`0600`), never printed or committed. Before changing the identity DB, take a hot backup (`VACUUM INTO`, or the identity service's own backup procedure) and verify `https://identity.bnadm.com/health` + `https://mochi.bnadm.com/api/health` afterward. Test the flow at `https://rani.bnadm.com/auth/member/login?prompt=login`: it must redirect to the identity sign-in page with PKCE/state/nonce.

## 9. Operations

```bash
# Logs (no raw IPs or secrets)
journalctl -u rani -f
journalctl -u caddy -n 50 --no-pager

# Service control
systemctl restart rani
systemctl status rani --no-pager

# Backups
runuser -u postgres -- pg_dump -Fc rani > /root/rani-db-$(date +%F).dump
tar -C /var/lib -czf /root/rani-media-$(date +%F).tar.gz rani
# Keep backups root-only (0600) and off-site; test restore periodically.

# Rollback to previous binary/web release
systemctl stop rani
mv /opt/rani /opt/rani.failed && mv /opt/rani.prev /opt/rani
systemctl start rani
curl -fsS http://127.0.0.1:8088/healthz
```

### Troubleshooting

| Symptom | Check |
| :--- | :--- |
| Public HTTPS health fails | `getent hosts rani.bnadm.com`, Caddy `journalctl -u caddy`, DNS A/AAAA and `:80` redirect block |
| `rani` fails to start | `journalctl -u rani -n 80`, `/etc/rani/rani.env` permissions/values, PostgreSQL `systemctl status postgresql` |
| 502 from Caddy | `curl -v http://127.0.0.1:8088/healthz`, `ss -ltnp | grep 8088` |
| Member login error | Client redirect URI/secret in identity DB vs `/etc/rani/rani.env`, `https://identity.bnadm.com/.well-known/openid-configuration` |
| Deploy fails | GitHub Actions logs, `VPS_*` secrets, `/root/.ssh/authorized_keys` contains the deploy public key |
