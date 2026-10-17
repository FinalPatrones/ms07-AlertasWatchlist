# Contratos — ms07 Alertas y Watchlist

> **Estado: borrador.** Solo se enuncian los endpoints y eventos que debe tener el servicio. Los esquemas de petición y respuesta, los códigos de error y el versionado se definirán durante el desarrollo.

**Convenciones de rutas**

- Las rutas públicas se exponen como `/api/<ruta>` a través de inf01 (Nginx) y requieren el JWT emitido por ms01.
- Watchlist y alertas son funcionalidades **premium**: se verifica el claim premium del token.

## Endpoints REST

| Método | Ruta | Acceso | Descripción |
|---|---|---|---|
| GET | `/watchlist` | JWT · premium | Acciones observadas por el usuario. |
| POST, DELETE | `/watchlist/{ticker}` | JWT · premium | Agrega o quita una acción. |
| GET, POST | `/alertas` | JWT · premium | Lista o crea reglas (ticker, dirección, umbral). |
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
| `AlertaDisparada` | `/soporte` | ms08, ms13 |

## Eventos consumidos

| Evento | Publicador | Efecto en ms07 |
|---|---|---|
| `SuscripcionActivada` | ms11 | Habilita watchlist y alertas del usuario. |
| `SuscripcionCancelada` | ms11 | Pausa las reglas del usuario. |
