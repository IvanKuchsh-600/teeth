#!/bin/sh
# Обновить CRM на сервере до последней версии с GitHub:  sh deploy/update.sh
set -eu
cd "$(dirname "$0")/.."
git pull --ff-only
docker compose -f docker-compose.prod.yml up -d --build
docker image prune -f >/dev/null
echo "Готово. Логи: docker compose -f docker-compose.prod.yml logs -f app"
