# RANI — راني

**منصة صور مغربية حرة و مجهولة — Minimalist Brutalist Moroccan anonymous imageboard.**
راني (RANI) هي صورة-بورد مغربية على طريقة 4chan: بلا تسجيل، بلا تتبع، و كلشي كيهضر بحرية باسم **Charmol**. تصفح، نشر، و ردود خدامين حتى بلا JavaScript، بتصميم بروتاليست مينيمالي عربي/لاتيني حديث، و بالدارجة، العربية، الأمازيغية، الفرنسية و الإنجليزية.

> Production domain: **https://rani.bnadm.com** · Optional member identity: **https://identity.bnadm.com/api/auth** (identity-desu OIDC)

---

## Overview

Rani is a lightweight, anonymous-first imageboard written in Go:

- **Anonymous by default ("Charmol")** — no account needed to read, post, upload, or reply. Optional tripcodes (`Name#secret`, `Name##secret`) and per-thread poster IDs.
- **No-JS core** — reading, posting, replying and navigation work without JavaScript; JS only enhances (PoW solving, quote previews, inline image expand, SSE live updates).
- **Privacy-first** — raw IP addresses are never stored; IPs are keyed-hashed into blind tokens; reverse proxy access logs are discarded; uploaded images are sanitized (EXIF/GPS stripped, re-encoded).
- **Self-hosted anti-abuse** — adaptive proof-of-work, a No-JS arithmetic CAPTCHA, and in-memory rate limiting. No Google reCAPTCHA, no third-party trackers.
- **Minimalist Brutalist design system** — obsidian dark-first + light toggle, sharp 0px geometry, vermilion accent, self-hosted `IBM Plex Sans Arabic` + `IBM Plex Mono`, bulletproof RTL/bidi isolation, full mobile responsiveness, instant client-side feed/catalog sorting and filtering.
- **First-class imageboard UX** — visible composer with drag/drop + `Ctrl+V` paste preview, hidden-for-JS PoW with No-JS CAPTCHA fallback, live SSE reply appending without reload, inline lightbox, hover quote previews, local post hiding, `(نتا)` own-post marker, reporting UI, animated GIF support, OpenGraph cards, PWA manifest, hash-chained public modlog.
- **Optional pseudonymous members** — login via **identity-desu** OIDC (no email/phone collected by Rani); posting stays anonymous unless the user opts in.
- **Isolated staff moderation** — separate staff accounts with roles (`janitor`, `mod`, `gmod`, `admin`), report queue, TOTP, and a public hash-chained `/modlog`.
- **Single binary + PostgreSQL** — one `rani` web binary and one `ranictl` admin CLI; `memory` driver for development.

## Features

| Area | What you get |
| :--- | :--- |
| Boards & threads | Bump-ordered boards, catalog view, thread pages, quoting (`>>123`), backlinks, stickies/locks, auto-archive/pruning |
| Identity | Default `Charmol` persona, classic & secure tripcodes, thread-scoped poster IDs, anonymous self-delete tokens |
| Media | Content-addressed deduplicated uploads, image validation/re-encoding, animated GIF preservation (stripped & re-encoded), static WebP thumbnails, safe display |
| Anti-abuse | Signed PoW challenges, arithmetic CAPTCHA, token-bucket rate limiting, reports |
| Moderation | Staff queue, delete/lock/sticky/ban actions, anonymized hash-chained modlog (`/modlog`) |
| Members | Optional OIDC login through identity-desu; anonymous posting always available |
| Ops | Docker image, Compose production stack, Caddy TLS config, VPS bootstrap script, GitHub Actions CI/CD, PostgreSQL backups |

## Quickstart (development)

Requirements: Go **1.23+** (see `go.mod`) and optionally Docker.

```bash
# Memory mode: no PostgreSQL needed. Templates/static come from web/.
RANI_ENV=development RANI_DRIVER=memory RANI_LISTEN_ADDR=:8080 go run ./cmd/rani
# or
make run
```

Open http://localhost:8080.

Postgres mode (local):

```bash
cp .env.example .env
# set RANI_ENV=development, RANI_DRIVER=postgres, RANI_DATABASE_URL=...
go run ./cmd/rani
```

Common tasks:

```bash
make test    # go test ./...
make vet     # go vet ./...
make build   # builds bin/rani and bin/ranictl
make fmt     # gofmt -s -w .
make tidy    # go mod tidy
```

Docker (local):

```bash
docker build -t rani:local .
docker run --rm -p 8080:8080 -e RANI_DRIVER=memory rani:local
```

## Production deployment overview

The production stack runs on a single Debian 13 VPS as a native systemd service (no Docker required):

```text
Internet ──HTTPS──▶ Caddy (80/443, auto TLS, access log discarded)
                        │ reverse_proxy 127.0.0.1:8088
                        ▼
              rani.service (systemd, user rani, /opt/rani, /var/lib/rani)
                        │
                        ▼
              PostgreSQL 17 (127.0.0.1:5432, database rani)
```

The reference deployment is live at **https://rani.bnadm.com**. An optional containerized alternative remains in `Dockerfile` and `deploy/compose/docker-compose.prod.yml`.

1. **DNS (Namecheap)** — add/verify an **A record** (`rani` → VPS IPv4) and **AAAA record** (`rani` → VPS IPv6) under **Advanced DNS** (BasicDNS). Do this before Caddy obtains a certificate.
2. **PostgreSQL 17** — install `postgresql`, create role/database `rani`, keep it bound to `127.0.0.1`.
3. **Environment** — `/etc/rani/rani.env` (root-owned `0600`) contains DB URL, random secrets, and the identity-desu OIDC client credentials.
4. **Service** — install `deploy/rani.service` to `/etc/systemd/system/`, `systemctl enable --now rani`; binaries and web assets live under `/opt/rani` (see workflow).
5. **Caddy** — append the `rani.bnadm.com` block from `deploy/Caddyfile.rani` plus the `:80` redirect for `@rani` to the host Caddyfile without touching existing sites; `caddy validate` then `systemctl reload caddy`.
6. **First staff account** — run `ranictl staff create --username <name> --role admin` with the environment loaded; on the reference VPS the initial admin credentials are stored root-only in `/root/rani-admin-credentials.txt` (read via SSH, then delete the file).

Full runbook (DNS, OIDC client, backups, logs, rollback, troubleshooting): **[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)**.

### GitHub Actions

- **CI** (`.github/workflows/ci.yml`): `go vet`, `go test`, PostgreSQL store integration tests, binary build, Docker build check.
- **Build and Deploy** (`.github/workflows/deploy.yml`): on push to `main` or manual dispatch, builds static Linux amd64 binaries (`rani`, `ranictl`), packages `bin/` + `web/`, uploads over SSH, atomically swaps `/opt/rani`, restarts `rani.service`, and verifies local + public HTTPS health.

Secrets under **Repository → Settings → Secrets and variables → Actions**:

| Secret | Required | Description |
| :--- | :---: | :--- |
| `VPS_HOST` | yes | VPS IPv4 / hostname (never committed to the repo) |
| `VPS_USER` | yes | SSH user (deploy key authorized for `root`) |
| `VPS_PORT` | no | SSH port, defaults to `22` |
| `VPS_SSH_KEY` | yes | Private ed25519 deploy key |
| `VPS_KNOWN_HOSTS` | recommended | `ssh-keyscan -H <VPS_HOST>` output; workflow falls back to live scan if unset |

## identity-desu OIDC integration

Member login is optional; anonymous posting never depends on it.

- **Issuer:** `https://identity.bnadm.com/api/auth`
- **Rani OAuth client** (registered in identity-desu as `Rani`):
  - Redirect URI: `https://rani.bnadm.com/auth/member/callback`
  - Post-logout URI: `https://rani.bnadm.com/`
  - Scopes: `openid profile email` (+ `offline_access`)
  - Confidential client (`client_secret_basic`), authorization code + PKCE
- **Rani environment (`/etc/rani/rani.env`, root-only):**
  ```dotenv
  RANI_OIDC_ISSUER=https://identity.bnadm.com/api/auth
  RANI_OIDC_CLIENT_ID=<client_id>
  RANI_OIDC_CLIENT_SECRET=<client_secret>
  RANI_OIDC_REDIRECT_URI=https://rani.bnadm.com/auth/member/callback
  RANI_OIDC_SCOPES="openid profile email"
  ```
- Rani stores only the OIDC `sub` and a chosen handle/display name — no email, phone, or real name. Leave `RANI_OIDC_ISSUER` empty to disable member login entirely. Posting always works without login as `Charmol`.

## Staff CLI

Staff are managed with `ranictl`. Passwords are hashed with Argon2id and TOTP is mandatory; **never** put staff passwords in environment files or the repository.

```bash
# On the production VPS (load env safely; values with spaces are preserved)
while IFS='=' read -r k v; do case "$k" in ''|\#*) continue;; esac; export "$k=$v"; done < <(grep -v '^#' /etc/rani/rani.env)
RANI_STAFF_PASSWORD='<strong-password>' /opt/rani/bin/ranictl staff create --username <name> --role admin

# Local development (memory mode caveat: state is not persisted)
go run ./cmd/ranictl staff create --username <name> --role mod
```

Roles: `janitor`, `mod`, `gmod`, `admin`. Staff sign in at `/staff/login`.

## Privacy & security summary

- **No raw IP storage** — client IPs are converted in memory to keyed HMAC tokens (`RANI_IP_SECRET`); databases and application logs never receive raw IPs.
- **No proxy access logs** — `deploy/Caddyfile.rani` discards access logs (`log { output discard }`); Caddy does not write client IPs or user agents to disk.
- **Media sanitization** — uploads are validated, metadata-stripped and re-encoded; SVG/HTML/executable polyglots are rejected.
- **No third-party trackers or CDNs** — all CSS/JS/fonts are served locally.
- **Security headers** — `X-Content-Type-Options: nosniff`, `Referrer-Policy`, `X-Frame-Options: DENY`, server banner hidden, TLS via Caddy automatic HTTPS.
- **Secret isolation** — every HMAC purpose uses its own independent secret; `.env*` files are git-ignored; CI uses a dedicated deploy key.
- **Least-privilege data** — optional members are keyed by OIDC subject only; moderation transparency via the public `/modlog`.

## Project layout

```text
Rani/
├── cmd/
│   ├── rani/               # Web server binary (HTTP, templates, OIDC, health)
│   └── ranictl/            # Admin CLI (staff, boards, migrations)
├── internal/               # Domain, store (Postgres/Memory), identity, abuse, auth, ...
├── web/                    # templates/ (Go html/template) and static/ (CSS, JS)
├── docs/
│   ├── DEPLOYMENT.md       # Production runbook
├── deploy/
│   ├── Caddyfile.rani      # Caddy site block for rani.bnadm.com
│   └── compose/
│       └── docker-compose.prod.yml
├── scripts/
│   └── vps-bootstrap.sh    # Debian 13 VPS bootstrap
├── .github/workflows/      # ci.yml, deploy.yml
├── Dockerfile              # Multi-stage build (Go 1.23 -> debian:bookworm-slim)
├── .dockerignore
├── .env.example            # Documented environment template
├── Makefile
└── LICENSE                 # MIT (PoorDoomer)
```

## License

MIT © PoorDoomer — see [LICENSE](LICENSE).
