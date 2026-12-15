# Запуск CRM на сервере

Сервер: Ubuntu с Docker. На нём может работать что-то ещё (например, другой проект) —
CRM запускается отдельно (проект `zybi`), занимает только порты **80** и **443**,
база данных наружу не открыта.

Что будет работать:

| Контейнер | Зачем |
|---|---|
| `zybi-app-1` | сама CRM |
| `zybi-db-1` | база PostgreSQL (данные в томе `zybi_pgdata`) |
| `zybi-caddy-1` | HTTPS: сам получает и продлевает сертификат |
| `zybi-backup-1` | копия базы каждый день в 03:00 в папку `/opt/zybi/backups`, хранит 30 дней |

## 1. Адрес сайта

**Свой домен** (например `crm.zybi.kz`): в панели, где куплен домен, добавьте запись

| Тип | Имя | Значение |
|---|---|---|
| A | `crm` (или `@` для самого домена) | IP сервера |

Запись начинает работать от нескольких минут до пары часов. Проверка: `ping crm.zybi.kz` — должен показать IP сервера.

**Пока домена нет** — бесплатный адрес от sslip.io, ничего настраивать не нужно:
`zybi.1-2-3-4.sslip.io`, где `1-2-3-4` — IP сервера через дефисы
(для IP `185.100.50.10` → `zybi.185-100-50-10.sslip.io`). Потом можно перейти на свой домен —
поменять `DOMAIN` в `.env` и перезапустить.

## 2. Установка (один раз)

Подключитесь к серверу (`ssh root@IP`) и выполните по очереди:

```sh
cd /opt
git clone https://github.com/IvanKuchsh-600/teeth.git zybi
cd zybi
cp .env.prod.example .env
sed -i "s/^POSTGRES_PASSWORD=.*/POSTGRES_PASSWORD=$(openssl rand -hex 24)/" .env
nano .env
```

В `nano` впишите адрес в строку `DOMAIN=` (например `DOMAIN=zybi.185-100-50-10.sslip.io`),
сохраните: **Ctrl+O**, **Enter**, выйти: **Ctrl+X**. Пароль базы уже сгенерирован.

Запуск:

```sh
docker compose -f docker-compose.prod.yml up -d --build
```

Первая сборка занимает 2–5 минут. Проверка:

```sh
docker compose -f docker-compose.prod.yml ps
docker compose -f docker-compose.prod.yml logs --tail 30 caddy app
```

Откройте `https://ВАШ_АДРЕС` — CRM попросит создать аккаунт владельца.

## 3. Обновление до новой версии

```sh
cd /opt/zybi && sh deploy/update.sh
```

Скачивает новый код с GitHub, пересобирает и перезапускает. Данные не трогаются.

## 4. Копии базы

```sh
ls -lh /opt/zybi/backups
```

Скачать копии себе на компьютер (в PowerShell на компьютере):

```powershell
scp root@IP:/opt/zybi/backups/*.sql.gz .
```

Сделать копию прямо сейчас:

```sh
cd /opt/zybi
docker compose -f docker-compose.prod.yml exec backup sh -c 'pg_dump --no-owner | gzip > /backups/zybi-manual-$(date +%F-%H%M).sql.gz'
```

Восстановить из копии (**текущие данные заменятся!**):

```sh
cd /opt/zybi
docker compose -f docker-compose.prod.yml stop app
docker compose -f docker-compose.prod.yml exec -T db sh -c 'dropdb -U "$POSTGRES_USER" --force "$POSTGRES_DB" && createdb -U "$POSTGRES_USER" "$POSTGRES_DB"'
gunzip -c backups/zybi-2026-12-20.sql.gz | docker compose -f docker-compose.prod.yml exec -T db sh -c 'psql -q -U "$POSTGRES_USER" "$POSTGRES_DB"'
docker compose -f docker-compose.prod.yml start app
```

## 5. Перенести данные с компьютера (по желанию)

Если в CRM на компьютере уже есть нужные данные — до того, как начнёте работать на сервере:

1. На компьютере (PowerShell, в папке `projectZybi`):
   ```powershell
   docker compose exec -T db pg_dump -U zybi --no-owner --no-privileges zybi > zybi-local.sql
   scp zybi-local.sql root@IP:/opt/zybi/
   ```
2. На сервере — восстановить, как в разделе 4, только последней командой:
   ```sh
   docker compose -f docker-compose.prod.yml exec -T db sh -c 'psql -q -U "$POSTGRES_USER" "$POSTGRES_DB"' < zybi-local.sql
   ```
   Пользователи и пароли переедут вместе с данными.

## Если что-то не работает

| Что видно | Что делать |
|---|---|
| Сайт не открывается | `docker compose -f docker-compose.prod.yml logs caddy` — Caddy пишет, почему не получил сертификат. Чаще всего домен ещё не указывает на IP или закрыты порты 80/443 в файрволе хостинга |
| «502» или пустая страница | `docker compose -f docker-compose.prod.yml logs app` |
| Порт 80 или 443 занят | `ss -tlnp \| grep -E ':(80\|443) '` — посмотреть, кто занял |
