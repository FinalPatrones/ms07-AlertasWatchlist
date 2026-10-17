# ms07 — Alertas y Watchlist

Microservicio de **Acciones UD**, plataforma web de day trading del proyecto final de *Diseño Arquitectural de Software y Patrones* (Universidad Distrital).

| Campo | Valor |
|---|---|
| ID | ms07 |
| Dominio | Mercado |
| Lenguaje / framework | Go · Gin |
| Almacenamiento | db01 PostgreSQL (`bd_alertas`) · db05 redis-state (índice) · db04 redis-cache (ticks) · db03 MongoDB (solo lectura) |
| Contratos | [contratos.md](contratos.md) (borrador) |
| Estado | Esqueleto del framework inicializado; sin lógica de negocio |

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

## Ejecución local

Esqueleto con Gin v1.12.0 (Go 1.25). El punto de entrada es `cmd/servidor/main.go`, con un endpoint `GET /salud`.

```bash
go test ./...             # pruebas
go run ./cmd/servidor     # levanta el servicio en http://localhost:8080 (variable PUERTO)
curl localhost:8080/salud
```

Requiere Go 1.25 o superior.

## Referencias

- Catálogo de arquitectura, sección 3.3 y Figuras 1 y 2.
- [contratos.md](contratos.md)
