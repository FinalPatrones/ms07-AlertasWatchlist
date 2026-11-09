# Alertas de precio en ms07 — 8 nov 2026

Tareas: AUD-169 (S6-03, ms07) y la parte de ms07 de AUD-208. Hasta hoy ms07 era el esqueleto de Gin y nadie publicaba `AlertaDisparada`: ms08 ya sabía avisarla (AUD-206), pero ningún usuario podía crear una alerta.

## Decisiones

- **Para cualquier usuario, con la puerta lista para premium.** La política de acceso es un puerto (`internal/acceso.Politica`). Hoy `Abierta`; `SoloPremium` se activa con `ALERTAS_SOLO_PREMIUM=true` y exige `X-Usuario-Premium: true`. ms01 ya devuelve esa cabecera en `/auth/verificar`, pero inf01 aún no la reenvía. Por eso `SoloPremium` falla cerrado: sin la cabecera, niega.
- **db01 manda; db05 acelera.** Las reglas viven en `bd_alertas`. El índice `alertas:{ticker}:{sobre|bajo}` (ZSET, umbral como score) se reconstruye al arrancar y con `POST /admin/alertas/reindexar`. Un fallo del índice no rompe la API: se registra y se corrige al reindexar.
- **Disparo transaccional.** El índice solo da candidatas (en float). Cada una se confirma en db01 con `SELECT … FOR UPDATE` y precisión decimal. En la misma transacción se escriben el disparo, el estado y el evento en el outbox. Una prueba con 5 disparos concurrentes confirma que se registra uno solo.
- **3FN:** el último disparo y el conteo se calculan desde `disparo_alerta`; no se guardan en la regla.
- **Enfriamiento de recurrentes:** 15 min por defecto (`ALERTAS_ENFRIAMIENTO`). Cada instancia guarda en memoria hasta cuándo, para no ir a db01 en cada tick. db01 sigue decidiendo.
- **Precios:** ms03 transmite solo los tickers con suscriptores (`PUBSUB CHANNELS`). ms07 hace `SUBSCRIBE` (no `PSUBSCRIBE`) por ticker con reglas activas: al cambiar una regla y cada 30 s, para enterarse de los cambios de otras instancias.
- **Ticker:** se valida con ms03 (`GET /cotizaciones/{ticker}`). Solo un 404 lo rechaza (422). Si ms03 no responde, la regla se acepta.
- **Evento E19** igual al contrato: montos como texto. El publicador copia las propiedades de ms01 (`message_id` = `eventId`, `type`, JSON, persistente, `app_id`), usa publisher confirms y reconecta en la siguiente vuelta si inf02 falla.
- **Migraciones embebidas** (`internal/postgres/migraciones`) con `pg_advisory_xact_lock`: el usuario `ms07` es dueño de `bd_alertas` y no hace falta otra herramienta.

## Verificación (8 nov, local con Docker)

- `make calidad`: build, vet, staticcheck y golangci-lint (0 problemas); pruebas con `-race` contra `postgres:18-alpine` y `rabbitmq:4-alpine` reales; **cobertura 91,7 %**.
- `make integracion`: 13/13 aserciones en Postman (crear, validar, aislar por usuario, pausar, historial, reindexar con y sin rol, eliminar, OpenAPI).
- Prueba de punta a punta (`internal/app`): regla por HTTP → `SUBSCRIBE ticks.AAPL` → tick publicado → disparo en db01.
- `docker build` del Dockerfile: imagen de 37 MB.
