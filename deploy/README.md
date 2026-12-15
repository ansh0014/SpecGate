# `deploy/` — DigitalOcean & Docker Swarm Infrastructure

## What This Folder Does
Manages local development and production **Docker Swarm** deployment on DigitalOcean:
- **`traefik/`** — Edge reverse proxy terminating HTTPS (Let's Encrypt) and forwarding traffic to `gateway:8080`.
- **`swarm.yml`** — Production Docker Swarm stack running on a private overlay network (`specgate_net`) with replicas, healthchecks, rolling updates, and Docker Swarm secrets. Only `traefik` exposes ports `80`/`443`; `gateway`, `verifier`, `compiler`, and `postgres` (`pgvector/pgvector:pg16`) stay isolated on the internal overlay network.
- **`dev.yml`** — Local Docker Compose stack for running Postgres+`pgvector`, `gateway`, `verifier`, and `compiler` on your machine.
- **`scripts/`** — `init.sh` (Swarm & secrets bootstrap), `migrate.sh` (applies `migrations/*.sql`), `deploy.sh` (`docker stack deploy`).

---

## Boilerplate

### `swarm.yml`
```yaml
version: "3.9"

services:
  traefik:
    image: traefik:v3.2
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - ./traefik/traefik.yml:/etc/traefik/traefik.yml:ro
      - traefik_certs:/letsencrypt
    networks:
      - specgate_net
    deploy:
      placement:
        constraints: [node.role == manager]

  gateway:
    image: ${REGISTRY}/specgate-gateway:${TAG:-latest}
    environment:
      PORT: "8080"
      VERIFIER_URL: "http://verifier:8081"
      COMPILER_URL: "http://compiler:8082"
    secrets:
      - specgate_hmac_secret
    networks:
      - specgate_net
    deploy:
      replicas: 2
      restart_policy:
        condition: on-failure
      labels:
        - "traefik.enable=true"
        - "traefik.http.routers.gateway.rule=Host(`${API_DOMAIN}`)"
        - "traefik.http.routers.gateway.entrypoints=websecure"
        - "traefik.http.routers.gateway.tls.certresolver=le"
        - "traefik.http.services.gateway.loadbalancer.server.port=8080"

  verifier:
    image: ${REGISTRY}/specgate-verifier:${TAG:-latest}
    environment:
      PORT: "8081"
    secrets:
      - postgres_dsn
    networks:
      - specgate_net
    deploy:
      replicas: 2
      restart_policy:
        condition: on-failure

  compiler:
    image: ${REGISTRY}/specgate-compiler:${TAG:-latest}
    environment:
      PORT: "8082"
    secrets:
      - postgres_dsn
      - embedding_api_key
    networks:
      - specgate_net
    deploy:
      replicas: 1
      restart_policy:
        condition: on-failure

  postgres:
    image: pgvector/pgvector:pg16
    environment:
      POSTGRES_DB: specgate
      POSTGRES_USER: specgate
      POSTGRES_PASSWORD_FILE: /run/secrets/postgres_password
    secrets:
      - postgres_password
    volumes:
      - pg_data:/var/lib/postgresql/data
    networks:
      - specgate_net
    deploy:
      placement:
        constraints: [node.role == manager]

networks:
  specgate_net:
    driver: overlay
    attachable: true

volumes:
  pg_data:
  traefik_certs:

secrets:
  specgate_hmac_secret:
    external: true
  postgres_password:
    external: true
  postgres_dsn:
    external: true
  embedding_api_key:
    external: true
```

### `scripts/deploy.sh`
```bash
#!/usr/bin/env bash
set -euo pipefail

docker stack deploy -c deploy/swarm.yml --with-registry-auth specgate
docker service ls --filter name=specgate
```
