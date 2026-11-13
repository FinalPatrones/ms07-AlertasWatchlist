# Backlog — ms07 Alertas y Watchlist

Tareas propias de este repositorio. Las globales y de interoperabilidad están en `ProyectoFinal/backlog.md`.

Estados: `[ ]` pendiente · `[~]` en curso · `[x]` hecho (con fecha).

## Hecho

- [x] 08-nov · Alertas de precio (AUD-169): reglas en `bd_alertas` (3FN, migraciones embebidas), índice ZSET en db05 reconstruible, `SUBSCRIBE ticks.{ticker}` en db04, disparo transaccional con fila bloqueada, enfriamiento de recurrentes y `AlertaDisparada` con outbox y publisher confirms hacia `/soporte`. Rama `feat/ms07/alertas/reglas-de-precio`. Apunte `2026-11-08-reglas-de-precio.md`.
- [x] 08-nov · Política de acceso como puerto (`Abierta` hoy, `SoloPremium` con `ALERTAS_SOLO_PREMIUM`).
- [x] 08-nov · Calidad: `Makefile`, staticcheck + golangci-lint, `calidad.yml` con PostgreSQL y RabbitMQ, colección Postman, OpenAPI en `/docs/`.

- [x] 13-nov · Watchlist (AUD-168): `GET /watchlist`, `POST|DELETE /watchlist/{ticker}`, tabla `watchlist_accion` (migración 002), validación con ms02 (`habilitada`), tope `WATCHLIST_MAX`, misma política premium que las alertas. Rama `feat/ms07/watchlist/premium`. Apunte `2026-11-13-watchlist.md`.

## Pendiente

- [ ] Limitar a premium: Nginx (inf04) reenvía `X-Usuario-Premium`, `ALERTAS_SOLO_PREMIUM=true` en Infisical `/ms07` y consumir `SuscripcionCancelada` para pausar reglas.
- [ ] Ruta `/ms07/docs/` en `inf04-Despliegue/nginx/acciones-ud-docs.conf` y en el índice `/docs/`.
- [ ] Limpieza periódica del outbox publicado (hoy crece sin borrar; es pequeño).
- [ ] Comparación con el comportamiento medio de ms03 (db03) para alertas por movimiento.
