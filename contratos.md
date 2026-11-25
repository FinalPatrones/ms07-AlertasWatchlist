# Contratos — ms07 Alertas y Watchlist

> **Estado:** alertas de precio (8 nov, AUD-169), watchlist (13 nov, AUD-168) y consumo de `SuscripcionActivada`/`SuscripcionCancelada` (24 nov) implementados; los esquemas están en la especificación OpenAPI (`GET /docs/openapi.json`).

**Convenciones de rutas**

- Las rutas públicas se exponen como `/api/<ruta>` a través de inf01 (Nginx) y requieren el JWT emitido por ms01.
- Watchlist y alertas son funcionalidades **premium**. Hoy la política es `Abierta` (cualquier usuario autenticado); con `ALERTAS_SOLO_PREMIUM=true` y la cabecera `X-Usuario-Premium` reenviada por inf01, `SoloPremium` responde 403 `premium_requerido` (ver README).

## Endpoints REST

| Método | Ruta | Acceso | Descripción |
|---|---|---|---|
| GET | `/watchlist` | JWT · premium | Acciones observadas por el usuario (`acciones`, `maximo`). |
| POST, DELETE | `/watchlist/{ticker}` | JWT · premium | Agrega (valida con ms02 que esté habilitada; 201 o 200 si ya estaba) o quita (204, idempotente) una acción. Máximo 50. |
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
| `SuscripcionActivada` | ms11 | **24-nov:** reanuda las reglas que ms07 pausó al terminar la suscripción (no las que pausó el usuario), sin pasar `ALERTAS_MAX_ACTIVAS`. El acceso a la API lo da la cabecera `X-Usuario-Premium`. |
| `SuscripcionCancelada` | ms11 | **24-nov:** con `cancelarAlFinal: false` (la suscripción terminó) pausa las reglas ACTIVA del usuario y las marca `pausada_por_sistema`. Con `cancelarAlFinal: true` y `periodoFin` futuro no hace nada: sigue premium hasta el fin del periodo, y ms11 avisa otra vez cuando termina. |

Cola `ms07.eventos` en `/soporte` (la crea inf05 con su DLQ). Idempotencia por `eventId` (tabla `evento_procesado`) y orden por usuario (`suscripcion_usuario`): un evento más viejo que el último aplicado se descarta. Un cuerpo inválido va a la DLQ; si db01 falla se reintenta 3 veces y luego va a la DLQ.
