# 2026-11-13 · Watchlist para usuarios premium (AUD-168, S6-02)

Rama: `feat/ms07/watchlist/premium`. Referencias: HU-45, RF-17.

## Qué se hizo

- **Endpoints:** `GET /watchlist`, `POST /watchlist/{ticker}` y `DELETE /watchlist/{ticker}`, detrás de inf01 en `/api/watchlist` (la ruta de Nginx ya existía).
- **Paquete `internal/watchlist`:** el dominio, con dos puertos:
  - `Repositorio`, implementado en PostgreSQL por `internal/postgres/watchlist.go` y en memoria por `internal/pruebas`;
  - `Catalogo`, implementado sobre ms02 por `internal/catalogo/ms02.go`.
- **Tabla `watchlist_accion`** en `bd_alertas` (migración `002_watchlist.sql`): clave `(usuario_id, ticker)` y `agregada_en`. Está en 3FN: el nombre de la empresa (ms02) y el precio (ms03) no se copian.

## Decisiones

- **Premium:** la watchlist usa la misma `Politica` que las alertas (`ALERTAS_SOLO_PREMIUM`).
  - Hoy está en `Abierta` porque ms11 (Stripe, AUD-167) todavía no existe y nadie puede volverse premium.
  - Con `SoloPremium` y la cabecera `X-Usuario-Premium` reenviada por inf01, un no premium recibe **403 `premium_requerido`**. Las pruebas lo verifican, que es el criterio de terminado de la tarea.
- **Validación con ms02:** la acción debe existir y estar `habilitada` (`GET /acciones/{ticker}`).
  - Si ms02 no responde, **no** se agrega (503 `catalogo_no_disponible`); la tarea pide confirmar que esté habilitada.
  - Las alertas, en cambio, aceptan la regla si ms03 no responde, porque ahí la validación es solo de existencia.
- **Idempotencia:**
  - `POST` de un ticker que ya está responde 200 con el existente;
  - `DELETE` de uno que no está responde 204.
  - Así un doble clic del frontend no produce errores.
- **Tope por usuario:** `WATCHLIST_MAX`, 50 por defecto. Un `pg_advisory_xact_lock` por usuario evita que altas simultáneas lo pasen (hay una prueba con 10 altas concurrentes).

## Verificación

- **`make calidad`** en un contenedor `golang:1.25`, con PostgreSQL 18 y RabbitMQ 4 reales:
  - `go build`, `go vet` y staticcheck sin hallazgos;
  - golangci-lint con 0 issues;
  - todas las pruebas en verde, con cobertura total de **92,2 %**.
- **Pruebas nuevas:**
  - servicio: agregar, repetir, tope, por usuario, quitar idempotente y validación con ms02 (no encontrado, deshabilitado, caído, sin catálogo);
  - adaptador de ms02 contra un `httptest`;
  - API: premium agrega y quita, **no premium recibe 403** en las tres rutas, y errores 400, 422, 503 y 500;
  - PostgreSQL: CRUD, tope concurrente y base cerrada;
  - `app`: la ruta queda montada y valida contra un ms02 simulado.
- **Postman:** la colección suma 8 peticiones de watchlist. Con Newman contra ms07 en contenedor y PostgreSQL real: **21 peticiones y 21 aserciones, 0 fallos**.
