# Backlog — ms07 Alertas y Watchlist

Tareas propias de este repositorio. Las globales y de interoperabilidad están en `ProyectoFinal/backlog.md`.

Estados: `[ ]` pendiente · `[~]` en curso · `[x]` hecho (con fecha).

## Hecho

- [x] 08-nov · Alertas de precio (AUD-169): reglas en `bd_alertas` (3FN, migraciones embebidas), índice ZSET en db05 reconstruible, `SUBSCRIBE ticks.{ticker}` en db04, disparo transaccional con fila bloqueada, enfriamiento de recurrentes y `AlertaDisparada` con outbox y publisher confirms hacia `/soporte`. Rama `feat/ms07/alertas/reglas-de-precio`. Apunte `2026-11-08-reglas-de-precio.md`.
- [x] 08-nov · Política de acceso como puerto (`Abierta` hoy, `SoloPremium` con `ALERTAS_SOLO_PREMIUM`).
- [x] 08-nov · Calidad: `Makefile`, staticcheck + golangci-lint, `calidad.yml` con PostgreSQL y RabbitMQ, colección Postman, OpenAPI en `/docs/`.

- [x] 13-nov · Watchlist (AUD-168): `GET /watchlist`, `POST|DELETE /watchlist/{ticker}`, tabla `watchlist_accion` (migración 002), validación con ms02 (`habilitada`), tope `WATCHLIST_MAX`, misma política premium que las alertas. Rama `feat/ms07/watchlist/premium`. Apunte `2026-11-13-watchlist.md`.

- [x] 24-nov · **Eventos de ms11:** consumidor de `ms07.eventos` (`/soporte`) para `SuscripcionCancelada` (pausa las reglas cuando termina la suscripción) y `SuscripcionActivada` (reanuda las que pausó el sistema, sin pasar el límite). Migración 003 (`pausada_por_sistema`, inbox `evento_procesado`, `suscripcion_usuario` para el orden). Un cambio del usuario quita la marca. Pruebas con PostgreSQL real y RabbitMQ en CI. Rama `feat/ms07/premium/eventos-suscripcion`. Apunte `2026-11-24-eventos-suscripcion.md`.

## Pendiente

- [ ] Poner `ALERTAS_SOLO_PREMIUM=true` en Infisical `prod` `/ms07` y correr inf05 (etiqueta `secretos`) **después** de desplegar la pantalla de pago del frontend (AUD-203). Nginx ya reenvía `X-Usuario-Premium` (inf04, 13-nov).
- [ ] Ruta `/ms07/docs/` en `inf04-Despliegue/nginx/acciones-ud-docs.conf` y en el índice `/docs/`.
- [ ] Limpieza periódica del outbox publicado (hoy crece sin borrar; es pequeño).
- [ ] Comparación con el comportamiento medio de ms03 (db03) para alertas por movimiento.
