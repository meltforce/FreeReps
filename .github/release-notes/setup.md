## Server Setup

**Fresh install:**

```bash
git clone https://github.com/meltforce/FreeReps.git
cd FreeReps
cp server/config.example.yaml server/config.yaml
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" > server/.env
# Edit config.yaml: choose Tailscale or application login
cd server && docker compose up -d
```

**Upgrade existing server:**

```bash
cd server
docker compose pull
docker compose up -d
```
