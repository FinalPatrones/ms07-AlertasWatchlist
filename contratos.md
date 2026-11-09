# Contratos — ms07 Alertas y Watchlist

> **Estado:** alertas de precio implementadas (8 nov, AUD-169); los esquemas están en la especificación OpenAPI (`GET /docs/openapi.json`). Watchlist sigue en borrador.

**Convenciones de rutas**

- Las rutas públicas se exponen como `/api/<ruta>` a través de inf01 (Nginx) y requieren el JWT emitido por ms01.
- Watchlist y alertas son funcionalidades **premium**. Hoy la política es `Abierta` (cualquier usuario autenticado); con `ALERTAS_SOLO_PREMIUM=true` y la cabecera `X-Usuario-Premium` reenviada por inf01, `SoloPremium` responde 403 `premium_requerido` (ver README).

## Endpoints REST

| Método | Ruta | Acceso | Descripción |
|---|---|---|---|
| GET | `/watchlist` | JWT · premium | Acciones observadas por el usuario. |
| POST, DELETE | `/watchlist/{ticker}` | JWT · premium | Agrega o quita una acción. |
| GET, POST | `/alertas` | JWT · premium | Lista o crea reglas (`ticker`, `direccion` SOBRE·BAJO, `umbral` hasta 4 decimales, `recurrente`). Máximo 50 activas por usuario. |
| PATCH, DELETE | `/alertas/{id}` | JWT · premium | Edita, pausa o elimina una regla. |
| GET | `/alertas/{id}/historial` | JWT · premium | Disparos de la regla. |
| POST | `/admin/alertas/reindexar` | JWT · administrador | Reconstruye el índice de db05 desde db01. |

## Canales consumidos (Redis Pub/Sub, db04)

| Canal | Publicador | Uso |
|---|---|---|
| `ticks.{ticker}` | ms03 | Evaluar las reglas en cada tick. |

## Eventos publicados (RabbitMQ, con outbox)

| Evento | Canal | Consumidores |
|---|---|---|
| `AlertaDisparada` | `/soporte` | ms08, ms09 (vía `#`), ms13 · cuerpo E19: `reglaId`, `usuarioId`, `ticker`, `direccion`, `umbral` y `precio` (texto decimal), `recurrente` |

## Eventos consumidos

| Evento | Publicador | Efecto en ms07 |
|---|---|---|
| `SuscripcionActivada` | ms11 | Pendiente (con `SoloPremium`): habilita watchlist y alertas del usuario. |
| `SuscripcionCancelada` | ms11 | Pendiente (con `SoloPremium`): pausa las reglas del usuario. |
