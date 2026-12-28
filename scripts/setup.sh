#!/bin/bash
#
# AgentRQ Quick Setup Script
# Generates required secrets and creates .env file
#
# Usage: ./scripts/setup.sh [local|production]
#

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

echo -e "${GREEN}╔══════════════════════════════════════════════════════════════╗${NC}"
echo -e "${GREEN}║         AgentRQ Setup Assistant                             ║${NC}"
echo -e "${GREEN}╚══════════════════════════════════════════════════════════════╝${NC}"
echo ""

# Determine environment
ENV_TYPE="${1:-local}"

if [[ "$ENV_TYPE" != "local" && "$ENV_TYPE" != "production" ]]; then
    echo -e "${RED}Error: Invalid environment. Use 'local' or 'production'${NC}"
    echo "Usage: ./scripts/setup.sh [local|production]"
    exit 1
fi

echo -e "${YELLOW}Setting up for: $ENV_TYPE environment${NC}"
echo ""

# A setting as the .env there is now has it, in any of the forms a shell or
# Compose reads: indented, exported, NAME = value or NAME: value, with a comment
# after it. Empty without one, or with nothing between quotes.
env_value() {
    [ -f .env ] && tr -d '\r' < .env | sed -nE "/^[[:space:]]*(export[[:space:]]+)?$1[[:space:]]*[=:]/{
        /[=:][[:space:]]*[\"']/!s/[[:space:]]+#.*//
        s/^[^=:]*[=:][[:space:]]*//
        s/^(\"\"|'')([[:space:]].*)?\$//
        s/[[:space:]]+\$//
        p
    }" | tail -n 1
}

# Check if .env already exists
if [ -f .env ]; then
    echo -e "${YELLOW}⚠  .env file already exists${NC}"
    read -p "Overwrite it? (y/N) " -n 1 -r
    echo
    if [[ ! $REPLY =~ ^[Yy]$ ]]; then
        echo "Cancelled."
        exit 1
    fi
fi

# Generate secrets
echo -e "${GREEN}✓ Generating secrets...${NC}"
JWT_SECRET=$(openssl rand -hex 32)
ROOT_TOKEN=$(openssl rand -hex 24)  # signs in, to the app and to /admin/login

echo -e "${GREEN}✓ Secrets generated${NC}"
echo ""

# Collect user input
if [ "$ENV_TYPE" = "production" ]; then
    echo ""
    echo -e "${YELLOW}Configure Production Environment${NC}"
    read -p "Domain (e.g., agentrq.mycompany.com): " DOMAIN
    read -p "Email for Let's Encrypt: " LE_EMAIL

    # A region is a deployment of its own; see docs/SETUP_PRODUCTION.md#regions-optional.
    echo ""
    echo -e "${YELLOW}Optional: Regions${NC}"
    echo "Run this script once per region, on that region's server."
    while true; do
        read -p "This server's region id, such as us (empty for no regions): " REGION
        if [ -z "$REGION" ]; then
            break
        fi
        if [[ ! "$REGION" =~ ^[a-z][a-z0-9-]{1,19}$ || "$REGION" == *- || "$REGION" == *mcp ]] ||
            [[ "$REGION" =~ ^(app|mcp|www|api|admin)$ ]]; then
            echo -e "${RED}2 to 20 lowercase letters, digits or -, starting with a letter, not ending in - or mcp, and not app, mcp, www, api or admin.${NC}"
            continue
        fi
        break
    done
    REGION_HOME=false
    if [ -n "$REGION" ]; then
        read -p "Is $REGION the home region, also served at app.$DOMAIN? (y/N) " -n 1 -r
        echo
        if [[ $REPLY =~ ^[Yy]$ ]]; then
            REGION_HOME=true
        fi
    fi
else
    DOMAIN="localhost"
    LE_EMAIL=""
    REGION=""
    REGION_HOME=false
fi

echo ""
echo -e "${YELLOW}Optional: Slack Integration${NC}"
read -p "Enable Slack? (y/N) " -n 1 -r
echo

ENABLE_SLACK=false
if [[ $REPLY =~ ^[Yy]$ ]]; then
    ENABLE_SLACK=true
    read -p "Slack Client ID: " SLACK_CLIENT_ID
    read -sp "Slack Client Secret: " SLACK_CLIENT_SECRET
    echo
    read -p "Slack Signing Secret: " SLACK_SIGNING_SECRET
    read -p "Slack App ID: " SLACK_APP_ID
fi

echo ""
echo -e "${YELLOW}Optional: PostgreSQL Database${NC}"
read -p "Use PostgreSQL? (y/N) " -n 1 -r
echo

USE_POSTGRES=false
if [[ $REPLY =~ ^[Yy]$ ]]; then
    USE_POSTGRES=true
    read -p "PostgreSQL Host (default: localhost): " -e PG_HOST
    PG_HOST=${PG_HOST:-localhost}
    read -p "PostgreSQL Port (default: 5432): " -e PG_PORT
    PG_PORT=${PG_PORT:-5432}
    read -p "PostgreSQL User (default: postgres): " -e PG_USER
    PG_USER=${PG_USER:-postgres}
    read -sp "PostgreSQL Password: " PG_PASSWORD
    echo
fi

# The encryption key is not made anew: what a server has stored opens only with
# the key it was stored with. Asked after the database, as one elsewhere cannot
# be looked for here.
# An example from a guide is no key of one's own, nor is one that is not 32
# bytes: a new server does not start on it, and one that has stored data with it
# needs it.
own_key() {
    local key=$1
    case $key in
        \"*) key=${key#\"}; key=${key%%\"*} ;;
        \'*) key=${key#\'}; key=${key%%\'*} ;;
    esac
    local LC_ALL=C # counts bytes
    # Two keys with a comma between are a server's own, while its key changes.
    if [ "${#key}" -eq 65 ] && [ "${key:32:1}" = , ]; then return 0; fi
    [ "${#key}" -eq 32 ] || return 1
    ! printf '%s' "$key" | grep -qiE 'change-me|^(0123456789abcdef|fedcba9876543210){2}$'
}
TOKEN_KEY=$(env_value AGENTRQ_SECRETS_ENCRYPTION_KEY || true)
if ! own_key "$TOKEN_KEY"; then
    # An existing .env may have it under this name.
    OLD_KEY=$(env_value AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY || true)
    TOKEN_KEY=${OLD_KEY:-$TOKEN_KEY}
fi
if ! own_key "$TOKEN_KEY"; then
    # Always asked: data in a volume or at another path cannot be seen from
    # here. What Enter answers follows what can.
    echo ""
    if [ -f .env ] || [ -e storage ] || [ -e _storage ] || [ "$USE_POSTGRES" = "true" ]; then
        read -p "No encryption key of your own is set here. Has a server already stored data? (Y/n) " -n 1 -r
        echo
        KEEP_KEY=y
        if [[ $REPLY =~ ^[Nn]$ ]]; then KEEP_KEY=n; fi
    else
        read -p "No encryption key of your own is set here. Has a server already stored data, say in a Docker volume? (y/N) " -n 1 -r
        echo
        KEEP_KEY=n
        if [[ $REPLY =~ ^[Yy]$ ]]; then KEEP_KEY=y; fi
    fi
    if [ "$KEEP_KEY" = y ]; then
        echo -e "${YELLOW}⚠  Leaving the key as it is, as that server needs. To give it a key of its own, see docs/ENCRYPTION_KEY.md${NC}"
    else
        TOKEN_KEY=$(openssl rand -hex 16)  # 32 bytes
    fi
fi

# Determine base URL
if [ "$ENV_TYPE" = "production" ]; then
    # In a region the web app is at the region's own host.
    BASE_URL="https://${REGION:+$REGION.}app.$DOMAIN"
    SSL_ENABLED="true"
    PORT="80"
else
    BASE_URL="http://localhost:2026"
    SSL_ENABLED="false"
    PORT="2026"
fi

# Generate .env file
echo ""
echo -e "${GREEN}✓ Generating .env file...${NC}"

# Kept, so nothing in it is lost to this run, or to the next.
if [ -f .env ]; then
    BACKUP=.env.backup.$(date +%Y%m%d-%H%M%S)-$$
    cp -p .env "$BACKUP"
    chmod 600 "$BACKUP"
    echo "  The previous one is kept as $BACKUP"
fi

# It holds every secret: for this account alone, before any is written.
touch .env
chmod 600 .env
cat > .env << EOF
# Generated by setup.sh on $(date)

# Environment: which of the server's own configs it starts with, and there is
# none for "local"
ENV=production
PORT=$PORT
AGENTRQ_BASE_URL=$BASE_URL
AGENTRQ_DOMAIN=$DOMAIN

# Region: this server's, and whether it is the home region
AGENTRQ_REGION=$REGION
AGENTRQ_REGION_HOME=$REGION_HOME

# Authentication
AGENTRQ_AUTH_JWT_SECRET=$JWT_SECRET
AGENTRQ_SECRETS_ENCRYPTION_KEY=$TOKEN_KEY
# Images before v0.31.0 leave root sign-in off without this. Newer ones have it
# on anyway unless an add-on signs people in: with such an add-on (AgentRQ
# Pro's), set false before the first start.
AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=true
AGENTRQ_AUTH_ROOT_ACCESS_TOKEN=$ROOT_TOKEN

# TLS
AGENTRQ_SSL_ENABLED=$SSL_ENABLED
AGENTRQ_SSL_LETSENCRYPT_EMAIL=$LE_EMAIL
AGENTRQ_SSL_CACHE_DIR=/_certs

# Database
AGENTRQ_SQLITE_ENABLED=$([ "$USE_POSTGRES" = "true" ] && echo "false" || echo "true")
AGENTRQ_SQLITE_DSN=./storage/agentrq.db

AGENTRQ_POSTGRES_ENABLED=$([ "$USE_POSTGRES" = "true" ] && echo "true" || echo "false")
AGENTRQ_POSTGRES_HOST=$PG_HOST
AGENTRQ_POSTGRES_PORT=$PG_PORT
AGENTRQ_POSTGRES_USER=$PG_USER
AGENTRQ_POSTGRES_PASSWORD=$PG_PASSWORD
AGENTRQ_POSTGRES_DBNAME=agentrq

# Slack Integration
AGENTRQ_SLACK_ENABLED=$([ "$ENABLE_SLACK" = "true" ] && echo "true" || echo "false")
AGENTRQ_SLACK_CLIENT_ID=$SLACK_CLIENT_ID
AGENTRQ_SLACK_CLIENT_SECRET=$SLACK_CLIENT_SECRET
AGENTRQ_SLACK_SIGNING_SECRET=$SLACK_SIGNING_SECRET
AGENTRQ_SLACK_APP_ID=$SLACK_APP_ID

# Email
AGENTRQ_SMTP_ENABLED=false
AGENTRQ_SMTP_HOST=
AGENTRQ_SMTP_PORT=587

# Security
AGENTRQ_DDOS_ENABLED=true
AGENTRQ_RATELIMIT_ENABLED=true
EOF

echo -e "${GREEN}✓ .env file created${NC}"
echo ""

# Create the storage directory, and in production the certificate directory,
# each the image's user's (uid 65534) alone. Storage holds the database and
# every attachment, and the certificate directory the TLS key: another account
# on this machine could otherwise read them, or replace what the server loads.
server_owns() {
    mkdir -p "$1"
    if chown 65534:65534 "$1" 2>/dev/null || sudo -n chown 65534:65534 "$1" 2>/dev/null; then
        chmod 0700 "$1" 2>/dev/null || sudo -n chmod 0700 "$1"
    else
        echo -e "${YELLOW}⚠ Could not give $1/ to the server's user. Run:${NC}"
        echo "    sudo chown 65534:65534 $1 && sudo chmod 0700 $1"
    fi
}
echo -e "${GREEN}✓ Creating storage directory...${NC}"
server_owns storage
if [ "$ENV_TYPE" = "production" ]; then
    server_owns certs
fi

echo ""
echo -e "${GREEN}╔══════════════════════════════════════════════════════════════╗${NC}"
echo -e "${GREEN}║                  Setup Complete!                            ║${NC}"
echo -e "${GREEN}╚══════════════════════════════════════════════════════════════╝${NC}"
echo ""

if [ "$ENV_TYPE" = "local" ]; then
    echo -e "${YELLOW}Next steps:${NC}"
    echo "  1. Start with Docker Compose:"
    echo -e "     ${GREEN}docker compose up -d${NC}"
    echo ""
    echo "  2. Open your browser:"
    echo -e "     ${GREEN}http://localhost:2026${NC}"
    echo ""
    echo "  3. Sign in with your root access token, also in .env:"
    echo -e "     ${GREEN}$ROOT_TOKEN${NC}"
else
    echo -e "${YELLOW}Next steps:${NC}"
    echo "  1. Verify .env file and adjust as needed"
    # The names this server answers at, and its certificate names.
    NAMES="app.$DOMAIN and mcp.$DOMAIN"
    if [ -n "$REGION" ]; then
        NAMES="$REGION.app.$DOMAIN and $REGION.mcp.$DOMAIN"
        if [ "$REGION_HOME" = "true" ]; then
            NAMES="$REGION.app.$DOMAIN, $REGION.mcp.$DOMAIN, app.$DOMAIN and mcp.$DOMAIN"
        fi
    fi
    echo "  2. Point $NAMES at this server,"
    echo "     with ports 80 and 443 reachable from the internet"
    echo "  3. Publish port 443 too: add \"443:443\" to the agentrq service's ports"
    echo "     in docker-compose.yml (docs/SETUP_PRODUCTION.md#3-configure-tlsssl)"
    echo "  4. Start with Docker Compose:"
    echo -e "     ${GREEN}docker compose up -d${NC}"
    echo ""
    echo "  5. Wait for Let's Encrypt certificate provisioning"
    echo "  6. Visit: $BASE_URL"
    if [ -n "$REGION" ]; then
        echo "  7. Sign in to $BASE_URL/admin/login with AGENTRQ_AUTH_ROOT_ACCESS_TOKEN"
        echo "     from .env, and list every region on the setup's Regions step."
        echo "     Enter the same list in every region, then restart each region's server."
    fi
    echo ""
    echo "Sign in with your root access token, also in .env:"
    echo -e "  ${GREEN}$ROOT_TOKEN${NC}"
fi

echo ""
echo "View logs: docker compose logs -f agentrq"
echo ""
