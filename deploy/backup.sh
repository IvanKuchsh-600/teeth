#!/bin/sh
# Ежедневная копия базы: /backups/zybi-ГГГГ-ММ-ДД.sql.gz (на сервере — папка ./backups).
# Делается в BACKUP_HOUR (по умолчанию 03:00) и сразу при запуске, если за сегодня копии нет.
# Копии старше BACKUP_KEEP_DAYS дней удаляются.
set -eu
HOUR="${BACKUP_HOUR:-03}"
KEEP="${BACKUP_KEEP_DAYS:-30}"
mkdir -p /backups

backup() {
	file="/backups/zybi-$(date +%F).sql.gz"
	tmp="$file.tmp"
	if pg_dump --no-owner --no-privileges | gzip -9 > "$tmp"; then
		mv "$tmp" "$file"
		echo "$(date '+%F %T') копия базы сохранена: $file ($(du -h "$file" | cut -f1))"
	else
		rm -f "$tmp"
		echo "$(date '+%F %T') ОШИБКА: копия базы не сделана" >&2
	fi
	find /backups -name 'zybi-*.sql.gz' -mtime +"$KEEP" -delete
}

# При запуске — сразу копия, если за сегодня её ещё нет.
[ -f "/backups/zybi-$(date +%F).sql.gz" ] || backup

while true; do
	sleep 600
	if [ "$(date +%H)" = "$HOUR" ] && [ ! -f "/backups/zybi-$(date +%F).sql.gz" ]; then
		backup
	fi
done
