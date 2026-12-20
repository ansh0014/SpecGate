#!/usr/bin/env bash
set -euo pipefail

docker stack deploy -c deploy/swarm.yml --with-registry-auth specgate
docker service ls --filter name=specgate
