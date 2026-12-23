#!/usr/bin/env bash
# Rani — one-time VPS bootstrap for Debian 13 (trixie)
# ----------------------------------------------------------------------------
# Run as a sudo-capable user on a fresh VPS (root via `sudo bash`):
#   curl -fsSL https://raw.githubusercontent.com/PoorDoomer/Rani/main/scripts/vps-bootstrap.sh -o vps-bootstrap.sh
#   sudo bash vps-bootstrap.sh
#
# What it does:
#   1. Installs: docker.io, docker compose plugin, caddy, git, curl, openssl
#   2. Clones (or fast-forwards) https://github.com/PoorDoomer/Rani into ~/rani
#   3. Creates ~/rani/.env.prod from .env.example with random generated secrets
#      (never committed, chmod 600, values never printed)
#   4. Installs deploy/Caddyfile.rani -> /etc/caddy/sites/rani.caddy and makes
#      sure /etc/caddy/Caddyfile imports /etc/caddy/sites/*.caddy
#   5. Validates + reloads Caddy
#
# Prerequisite: the DNS A record for rani.bnadm.com must already point to this
# server before Caddy can obtain its TLS certificate.
# ----------------------------------------------------------------------------
set -euo pipefail

REPO_URL="https://github.com/PoorDoomer/Rani.git"
REPO_DIR="${REPO_DIR:-$HOME/rani}"
DOMAIN="rani.bnadm.com"
CADDY_SITES_DIR="/etc/caddy/sites"
CADDY_MAIN="/etc/caddy/Caddyfile"

log()  { printf '\033[1;34m[rani-bootstrap]\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m[rani-bootstrap]\033[0m WARNING: %s\n' "$*" >&2; }
die()  { printf '\033[1;31m[rani-bootstrap]\033[0m ERROR: %s\n' "$*" >&2; exit 1; }

if [ "${EUID:-$(id -u)}" -ne 0 ]; then
  die "Please run as root (e.g. 'sudo bash $0')."
fi

if ! command -v apt-get >/dev/null 2>&1; then
  die "This script targets Debian 13 with apt-get."
fi

export DEBIAN_FRONTEND=noninteractive

# ---------------------------------------------------------------------------
# 1. System packages
# ---------------------------------------------------------------------------
log "Updating apt package lists..."
apt-get update -y

log "Installing base tools..."
apt-get install -y --no-install-recommends ca-certificates curl git openssl gnupg

if ! command -v docker >/dev/null 2>&1; then
  log "Installing docker.io..."
  apt-get install -y docker.io
else
  log "Docker already installed."
fi

# Docker Compose v2 plugin. Debian names the package `docker-compose-plugin`
# on some releases and `docker-compose` (v2) on others; fall back gracefully.
if docker compose version >/dev/null 2>&1; then
  log "Docker Compose plugin already available."
else
  log "Installing Docker Compose plugin..."
  if ! apt-get install -y docker-compose-plugin 2>/dev/null; then
    warn "'docker-compose-plugin' not found; trying Debian's 'docker-compose' (v2) package."
    apt-get install -y docker-compose || die "Could not install Docker Compose. Install it manually and re-run."
  fi
  docker compose version >/dev/null 2>&1 || die "Docker Compose plugin still not available ('docker compose version' failed)."
fi

CADDY_MANAGED=1
if ! command -v caddy >/dev/null 2>&1; then
  if ss -ltn 2>/dev/null | grep -Eq ':(80|443)[[:space:]]'; then
    warn "Ports 80/443 are already in use (an existing reverse proxy, possibly Docker Caddy). Skipping host Caddy install."
    CADDY_MANAGED=0
  else
    log "Installing caddy..."
    apt-get install -y caddy
  fi
else
  log "Caddy already installed."
fi
if docker ps --format '{{.Names}} {{.Image}}' 2>/dev/null | grep -qi caddy; then
  warn "A Docker Caddy container is running; host /etc/caddy edits may not apply to it. Add deploy/Caddyfile.rani to that Caddy config manually."
fi

systemctl enable --now docker >/dev/null 2>&1 || true

# ---------------------------------------------------------------------------
# 2. Checkout / update the repository
# ---------------------------------------------------------------------------
if [ -d "$REPO_DIR/.git" ]; then
  log "Updating existing checkout in $REPO_DIR..."
  git -C "$REPO_DIR" fetch origin main
  git -C "$REPO_DIR" reset --hard origin/main
else
  log "Cloning $REPO_URL into $REPO_DIR..."
  git clone "$REPO_URL" "$REPO_DIR"
fi

[ -f "$REPO_DIR/.env.example" ] || die "$REPO_DIR/.env.example not found — is the repository checked out correctly?"
[ -f "$REPO_DIR/deploy/Caddyfile.rani" ] || die "$REPO_DIR/deploy/Caddyfile.rani not found."

# ---------------------------------------------------------------------------
# 3. Generate .env.prod with fresh random secrets
# ---------------------------------------------------------------------------
ENV_FILE="$REPO_DIR/.env.prod"

if [ -f "$ENV_FILE" ]; then
  log ".env.prod already exists — leaving it untouched (delete it manually to regenerate)."
else
  log "Generating .env.prod with random secrets (openssl rand)..."
  cp "$REPO_DIR/.env.example" "$ENV_FILE"
  chmod 600 "$ENV_FILE"

  # Replace `KEY=...` with a generated hex value. Values are hex only, so they
  # are safe inside `sed` replacement strings.
  set_hex() {
    local key="$1" bytes="${2:-32}" value
    value="$(openssl rand -hex "$bytes")"
    sed -i "s|^${key}=.*|${key}=${value}|" "$ENV_FILE"
  }

  # Database credentials (username/db are not secrets; password is).
  set_hex POSTGRES_PASSWORD 24
  PG_PASS="$(grep -E '^POSTGRES_PASSWORD=' "$ENV_FILE" | head -n1 | cut -d= -f2-)"
  sed -i "s|^RANI_DATABASE_URL=.*|RANI_DATABASE_URL=postgres://rani:${PG_PASS}@127.0.0.1:5432/rani?sslmode=disable|" "$ENV_FILE"
  unset PG_PASS

  # One independent 32-byte key per secret.
  for key in \
    RANI_MEDIA_SECRET \
    RANI_IP_SECRET \
    RANI_SESSION_SECRET \
    RANI_CSRF_SECRET \
    RANI_TRIPCODE_SECRET \
    RANI_DELETE_SECRET \
    RANI_POW_SECRET \
    RANI_CAPTCHA_SECRET \
    RANI_STAFF_SESSION_SECRET \
    RANI_PASS_ISSUE_SECRET \
    RANI_BOARD_DAILY_SECRET; do
    set_hex "$key" 32
  done

  # OIDC secrets are filled in manually after registering the OAuth client
  # in identity-desu; keep them as placeholders until then.
  log "Secrets generated. OIDC client credentials remain placeholders for now."

  # Warn loudly (without printing values) if any change-me placeholders remain.
  if grep -q '=change-me$' "$ENV_FILE"; then
    warn "Some values in .env.prod are still 'change-me' (expected: RANI_OIDC_CLIENT_ID / RANI_OIDC_CLIENT_SECRET until identity-desu is configured)."
  fi
fi

# ---------------------------------------------------------------------------
# 4. Install Caddy site config (conservative: never clobber existing sites)
# ---------------------------------------------------------------------------
if [ "$CADDY_MANAGED" = "1" ]; then
  log "Installing Caddy site config for $DOMAIN..."
  mkdir -p "$CADDY_SITES_DIR"
  install -m 644 "$REPO_DIR/deploy/Caddyfile.rani" "$CADDY_SITES_DIR/rani.caddy"
  if [ ! -f "$CADDY_MAIN" ]; then
    printf '# Managed by Rani bootstrap\nimport %s/*.caddy\n' "$CADDY_SITES_DIR" > "$CADDY_MAIN"
  elif grep -q 'root \* /usr/share/caddy' "$CADDY_MAIN" && ! grep -q 'reverse_proxy' "$CADDY_MAIN"; then
    cp -n "$CADDY_MAIN" "${CADDY_MAIN}.orig"
    printf '# Managed by Rani bootstrap (original saved as %s.orig)\nimport %s/*.caddy\n' "$CADDY_MAIN" "$CADDY_SITES_DIR" > "$CADDY_MAIN"
    log "Replaced stock Caddyfile (backup at ${CADDY_MAIN}.orig)."
  elif ! grep -q "import ${CADDY_SITES_DIR}/\*.caddy" "$CADDY_MAIN"; then
    cp -n "$CADDY_MAIN" "${CADDY_MAIN}.rani-bak" 2>/dev/null || true
    printf '\n# Rani site blocks\nimport %s/*.caddy\n' "$CADDY_SITES_DIR" >> "$CADDY_MAIN"
    log "Appended import line to existing $CADDY_MAIN (backup: ${CADDY_MAIN}.rani-bak)."
  else
    log "Caddyfile already imports $CADDY_SITES_DIR/*.caddy."
  fi
  log "Validating Caddy configuration..."
  caddy validate --config "$CADDY_MAIN" --adapter caddyfile
  if systemctl is-active --quiet caddy; then
    log "Reloading Caddy (zero-downtime)..."
    systemctl reload caddy
  else
    log "Starting Caddy..."
    systemctl enable --now caddy >/dev/null 2>&1 || true
  fi
else
  log "Skipped host Caddy changes. Add this site block to your existing reverse proxy manually:"
  cat "$REPO_DIR/deploy/Caddyfile.rani"
fi

# ---------------------------------------------------------------------------
# 5. Next steps
# ---------------------------------------------------------------------------
cat <<EOF

====================================================================
 Rani bootstrap complete.
====================================================================

Next steps:
  1. DNS: in Namecheap add an A record  rani  ->  <this server's public IPv4>
     (and AAAA if you use IPv6). Wait for it to resolve before relying on TLS:
       getent hosts ${DOMAIN}

  2. Review ${ENV_FILE} (chmod 600). Generated secrets are already filled in.
     Fill in OIDC credentials after registering the Rani OAuth client in
     identity-desu (issuer https://identity.bnadm.com/api/auth):
       RANI_OIDC_CLIENT_ID=...
       RANI_OIDC_CLIENT_SECRET=...
     Redirect URI: https://${DOMAIN}/auth/member/callback
     Scopes:       openid profile email

  3. Firewall: allow inbound TCP 22, 80, 443 (e.g. 'ufw allow 80,443/tcp').

  4. First deploy (or let GitHub Actions do it):
       cd ${REPO_DIR}
       docker compose -f deploy/compose/docker-compose.prod.yml --env-file .env.prod up -d --build

  5. Verify:
       curl -fsS https://${DOMAIN}/healthz
       docker compose -f deploy/compose/docker-compose.prod.yml --env-file .env.prod ps

  6. Create the first staff account (password is prompted, never stored in env):
       docker compose -f deploy/compose/docker-compose.prod.yml --env-file .env.prod exec rani \\
         /app/ranictl staff create --username <name> --role admin

  7. GitHub Actions secrets (repo Settings > Secrets and variables > Actions):
       VPS_HOST, VPS_USER, VPS_PORT (22), VPS_SSH_KEY, VPS_KNOWN_HOSTS
     See docs/DEPLOYMENT.md for the full runbook.
EOF
