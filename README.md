# ms07 — Alertas y Watchlist

Microservicio de **Acciones UD**, plataforma web de day trading del proyecto final de *Diseño Arquitectural de Software y Patrones* (Universidad Distrital).

| Campo | Valor |
|---|---|
| ID | ms07 |
| Dominio | Mercado |
| Lenguaje / framework | Go · Gin |
| Almacenamiento | db01 PostgreSQL (`bd_alertas`) · db05 redis-state (índice) · db04 redis-cache (ticks) · db03 MongoDB (solo lectura) |
| Contratos | [contratos.md](contratos.md) (borrador) |
| Estado | Alertas de precio en producción (reglas, evaluación por ticks, `AlertaDisparada` con outbox), watchlist (AUD-168, 13 nov) y pausa/reanudación por los eventos de ms11 (24 nov). |

## Qué hace

Gestiona las **listas de observación** y las **reglas de alerta de precio** de cada usuario, y las evalúa contra el flujo de precios en tiempo real.

- Watchlist: agregar y quitar acciones (funcionalidad premium).
- Reglas de alerta por encima o por debajo de un umbral, y por movimientos de los activos observados.
- Comparación del comportamiento actual con el comportamiento medio calculado por ms03 (lectura de db03).
- Verificación de la condición premium mediante el claim del token y los eventos de ms11.
- Índice de reglas en db05 como conjuntos ordenados por umbral, reconstruible desde db01.
- Disparo único por regla, o con tiempo de enfriamiento si la regla es recurrente.
- Publicación de `AlertaDisparada` y registro del historial de disparos.

## Para qué lo hace

Un day trader no puede mirar la pantalla todo el día: necesita que el sistema le avise cuando una acción cruza el precio que le interesa. Con muchos usuarios y muchas reglas personalizadas, recorrer todas las reglas en cada tick no escala. ms07 resuelve la evaluación en tiempo logarítmico y **solo notifica**: no ejecuta órdenes. Las órdenes condicionales (limit, stop, take profit) las ejecuta el broker vía ms05.

## Cómo lo hace

**Stack previsto**

- Go con **Gin** para la API REST de watchlist y alertas.
- `go-redis` para suscribirse a `ticks.*` (db04) y consultar el índice (db05).
- Driver de PostgreSQL para la fuente de verdad y `amqp091-go` para RabbitMQ.

**Evaluación por rangos**

1. Las reglas se guardan en db01 (fuente de verdad) y se indexan en db05 como ZSET por ticker: `alertas:{ticker}:sobre` y `alertas:{ticker}:bajo`, con el umbral como score.
2. Por cada tick de `ticks.{ticker}`, una consulta de rango (`ZRANGEBYSCORE`) devuelve solo las reglas que se cumplieron, sin recorrer las demás.
3. Por cada regla cumplida se publica `AlertaDisparada` (con outbox) y se marca el disparo o el enfriamiento.
4. Si se pierde el índice, `POST /admin/alertas/reindexar` lo reconstruye desde db01.

**Datos**

| Almacén | Contenido |
|---|---|
| db01 · `bd_alertas` | watchlists, reglas, historial de disparos (fuente de verdad), outbox |
| db05 | `alertas:{ticker}:bajo`, `alertas:{ticker}:sobre` (índice) |
| db04 | suscripción a `ticks.*` |
| db03 | series y estadísticas de ms03 (solo lectura) |

**Eventos**

- Publica: `AlertaDisparada` (`/soporte`).
- Consume: `ticks.{ticker}` (Redis Pub/Sub), `SuscripcionActivada` y `SuscripcionCancelada` (ms11).

**Principios de diseño**

| Principio | Qué facilita |
|---|---|
| Fuente de verdad separada del índice | db01 manda; db05 solo acelera y se puede reconstruir. |
| Estructura de datos acorde al problema | Los ZSET evalúan miles de reglas en tiempo logarítmico. |
| Consumidor sin estado | Se reinicia o escala sin perder reglas. |
| Desacoplamiento | Solo emite `AlertaDisparada`; no sabe por qué canal llega al usuario. |

## Pendientes

- El catálogo tiene una diferencia: las figuras dicen que ms07 "solo lee db03" y compara contra el comportamiento medio, y le atribuyen también `FluctuacionSignificativa`; la ficha y la tabla de eventos describen la evaluación por ZSET sobre los ticks y asignan `FluctuacionSignificativa` a ms03. Este README toma ambas descripciones; hay que unificarlas en el catálogo.

## API (implementada el 8 nov, AUD-169)

Detrás de inf01 en `/api/alertas` y `/api/admin/alertas`; especificación en `GET /docs/openapi.json` (Swagger UI en `/docs/`, por la IP en `/ms07/docs/`).

| Método | Ruta | Qué hace |
|---|---|---|
| GET | `/alertas` | Reglas del usuario con su último disparo y conteo, más `maximoActivas` y `enfriamientoSegundos`. |
| POST | `/alertas` | Crea una regla ACTIVA: `{ticker, direccion: SOBRE\|BAJO, umbral, recurrente}`. Valida el ticker con ms03 (`GET /cotizaciones/{ticker}`); si ms03 no responde, la acepta. |
| PATCH | `/alertas/{id}` | Cambia `direccion`, `umbral`, `recurrente` o `estado` (`PAUSADA` la saca de la evaluación; `ACTIVA` la reanuda o reactiva una `DISPARADA`). |
| DELETE | `/alertas/{id}` | Borra la regla y su historial. |
| GET | `/alertas/{id}/historial` | Los 100 disparos más recientes. |
| POST | `/admin/alertas/reindexar` | Solo `ADMINISTRADOR`: reconstruye el índice de db05 desde db01 (también se hace al arrancar). |

Errores `{error, mensaje}`: `datos_invalidos` (400), `sin_identidad` (401), `premium_requerido` / `sin_permiso` (403), `regla_no_encontrada` (404, también si es de otro usuario), `limite_reglas` (409), `ticker_no_encontrado` (422).

**Evaluación:** un tick de `ticks.{ticker}` → `ZRANGEBYSCORE` en `alertas:{ticker}:sobre|bajo` → por cada candidata, una transacción en db01 con la fila bloqueada (`FOR UPDATE`) que confirma con precisión decimal que sigue ACTIVA, que el precio la cumple y que pasó el enfriamiento; inserta `disparo_alerta`, deja la regla `DISPARADA` si no es recurrente y escribe `AlertaDisparada` en el outbox. Dos instancias o dos ticks a la vez no duplican el aviso. El relevo publica el outbox en `/soporte` (`acciones.eventos`, clave `AlertaDisparada`, `message_id` = `eventId`, persistente, publisher confirms) y ms08 avisa por el canal de `ALERTA_PRECIO`.

**Suscripción a precios:** ms07 hace `SUBSCRIBE ticks.{ticker}` por cada ticker con reglas activas (al cambiar una regla y cada 30 s). Así ms03 sabe qué transmitir (lee `PUBSUB CHANNELS`).

## Watchlist (implementada el 13 nov, AUD-168)

Detrás de inf01 en `/api/watchlist`. Usa la misma `Politica` que las alertas: con `ALERTAS_SOLO_PREMIUM=true` un usuario no premium recibe 403 `premium_requerido`.

| Método | Ruta | Qué hace |
|---|---|---|
| GET | `/watchlist` | `{acciones: [{ticker, agregadaEn}], maximo}`, la más reciente primero. |
| POST | `/watchlist/{ticker}` | Agrega la acción: 201 nueva, 200 si ya estaba. Confirma con ms02 (`GET /acciones/{ticker}`) que exista y esté habilitada. |
| DELETE | `/watchlist/{ticker}` | Quita la acción. Idempotente: 204 aunque no estuviera. |

Errores: `datos_invalidos` (400, formato del ticker), `premium_requerido` (403), `limite_watchlist` (409, máximo `WATCHLIST_MAX`), `ticker_no_encontrado` / `ticker_no_habilitado` (422, según ms02), `catalogo_no_disponible` (503).

- **ms02 caído:** a diferencia de las alertas, que aceptan la regla si ms03 no responde, la watchlist **no** agrega sin confirmar, porque la regla de AUD-168 exige que la acción esté habilitada en ms02.
- **Datos:** tabla `watchlist_accion` (`usuario_id`, `ticker`, `agregada_en`) en `bd_alertas`, con clave `(usuario_id, ticker)`, 3FN. Un candado por usuario impide que dos altas simultáneas pasen el tope.
- **Lo que no guarda:** el precio y el nombre de la empresa. El frontend los pide a ms03 y ms02.

## Acceso: hoy cualquier usuario, mañana solo premium

`internal/acceso` define el puerto `Politica` con dos implementaciones: `Abierta` (vigente) y `SoloPremium`. Aplica a las alertas y a la watchlist. La API no cambia. Para limitar a premium (cuando exista ms11 y haya usuarios premium):

1. **inf04 (Nginx):** reenviar la cabecera que ms01 ya devuelve en `/auth/verificar`: `auth_request_set $usuario_premium $upstream_http_x_usuario_premium;` y `proxy_set_header X-Usuario-Premium $usuario_premium;`.
2. **Infisical `prod` `/ms07`:** `ALERTAS_SOLO_PREMIUM=true` y correr el workflow de inf05 (etiqueta `secretos`). Sin la cabecera del paso 1, `SoloPremium` niega a todos (falla cerrado).
3. **Hecho (24-nov):** ms07 consume `ms07.eventos` (`internal/eventos/consumidor.go`). Cuando la suscripción termina (`SuscripcionCancelada` con `cancelarAlFinal: false`) pausa las reglas ACTIVA del usuario y las marca `pausada_por_sistema`, así dejan de evaluarse y de avisar. Con `SuscripcionActivada` reanuda solo esas, sin pasar `ALERTAS_MAX_ACTIVAS`. Una regla que el usuario pausó, o que editó después, no se toca. Una cancelación programada no pausa nada: el usuario conserva Premium hasta `periodoFin`. Idempotente por `eventId` y con descarte de eventos viejos por usuario.

**Orden para activar:** desplegar el frontend con la pantalla de pago (AUD-203), comprobar que un usuario puede volverse premium y solo entonces poner `ALERTAS_SOLO_PREMIUM=true`. Si se activa antes, nadie puede pagar para desbloquearse.

El frontend ya muestra el muro Premium con un 403 `premium_requerido`.

## Configuración

| Variable | Origen | Por defecto |
|---|---|---|
| `DATABASE_URL`, `REDIS_STATE_URL`, `REDIS_CACHE_URL`, `RABBITMQ_URL_SOPORTE` | `ms07.datos.env` (inf05, rol `bases_datos`) | `DATABASE_URL` obligatoria; sin db05 el índice va en memoria, sin db04 no se evalúa, sin inf02 los eventos esperan en el outbox. |
| `ALERTAS_SOLO_PREMIUM` | Infisical `/ms07` | `false` |
| `ALERTAS_MAX_ACTIVAS` | Infisical `/ms07` | `50` reglas ACTIVA por usuario |
| `ALERTAS_ENFRIAMIENTO` | Infisical `/ms07` | `15m` entre avisos de una regla recurrente |
| `MS03_URL` | — | `http://ms03:8080` (`no` = no validar el ticker) |
| `MS02_URL` | — | `http://ms02:8000`: valida las acciones de la watchlist (`no` = no validar, solo en local) |
| `WATCHLIST_MAX` | Infisical `/ms07` | `50` acciones por usuario |
| `OUTBOX_INTERVALO`, `TICKS_RESINCRONIZAR`, `SALUD_TIEMPO_CHEQUEO` | — | `1s`, `30s`, `2s` |

`GET /salud` muestra la política, los tickers suscritos y el estado de db01 (503 si falla), db05, db04 e inf02 (más de 100 eventos sin publicar = error).

## Ejecución local

```bash
make bases                 # PostgreSQL y RabbitMQ temporales; imprime MS07_PG_PRUEBAS y RABBIT_URL_PRUEBAS
export MS07_PG_PRUEBAS=… RABBIT_URL_PRUEBAS=…
make calidad               # build, vet, staticcheck, golangci-lint y pruebas (cobertura >= 80 %)
make integracion           # ms07 contra esa base y la colección Postman (postman/)
make local                 # http://localhost:8107; pase X-Usuario-Id como lo haría inf01
make bases-detener
```

## Licencia

Software propietario. © 2026 Daniel Mateo Ballesteros Molina, Carlos Alberto Barriga Gamez, Laura Culma y Alejandro Nuñez. Todos los derechos reservados.

No se permite usar, copiar, modificar, distribuir ni desplegar este código sin autorización escrita de los titulares. El docente y los evaluadores de la Universidad Distrital pueden consultarlo y ejecutarlo para revisarlo y calificarlo. Las dependencias de terceros conservan sus propias licencias. Las condiciones completas están en [`LICENSE`](LICENSE).
