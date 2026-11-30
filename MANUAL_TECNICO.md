# Manual técnico — ms07: Alertas y Watchlist

## 1. Descripción general

**ms07** permite a los usuarios de **Acciones UD** mantener una lista de acciones de interés y configurar alertas de precio. Evalúa reglas sobre los ticks publicados por ms03 y emite `AlertaDisparada` para que otros componentes, especialmente ms08, entreguen la notificación.

Sus funciones son crear, listar, modificar, pausar, reactivar y eliminar reglas; registrar sus disparos; mantener watchlist por propietario; reconstruir el índice de evaluación y aplicar una política configurable de acceso premium. Consume cambios de suscripción para pausar o reanudar reglas administradas por el sistema.

La watchlist conserva símbolos y fecha de incorporación. Nombre de empresa y precio se consultan en ms02/ms03. El motor compara umbrales explícitos de precio; la entrega por correo u otros canales corresponde a ms08.

## 2. Tecnologías y arquitectura interna

| Tecnología | Versión / uso |
|---|---|
| Go | `1.25.14` en el módulo |
| Gin | `1.12.0`; API HTTP |
| pgx/v5 | `5.7.6`; PostgreSQL y pool |
| go-redis/v9 | `9.22.0`; índice y suscripciones de precios |
| amqp091-go | `1.10.0`; publicación y consumo RabbitMQ |
| shopspring/decimal | `1.6.0`; confirmación decimal de umbrales |
| UUID | Identificadores de reglas, disparos y eventos |
| openapi-go y swgui | OpenAPI y Swagger UI |
| slog, context, goroutines | Logs, cancelación y procesos concurrentes |
| staticcheck, golangci-lint, go test | Calidad y detector de carreras |

Dependencias en [go.mod](go.mod) y [go.sum](go.sum).

| Ruta | Responsabilidad |
|---|---|
| [cmd/servidor](cmd/servidor) | Arranque y ciclo de vida HTTP |
| [internal/app](internal/app) | Configuración, composición, salud y procesos de fondo |
| [internal/acceso](internal/acceso) | Identidad y políticas Abierta/SoloPremium |
| [internal/alertas](internal/alertas) | Reglas, evaluación y efectos de suscripción |
| [internal/watchlist](internal/watchlist) | Casos de uso y límites de watchlist |
| [internal/api](internal/api) | Rutas, DTO, autorización y documentación |
| [internal/postgres](internal/postgres) | Repositorios, transacciones, migraciones y outbox |
| [internal/indice](internal/indice) | Índice Redis y alternativa en memoria |
| [internal/ticks](internal/ticks) | Suscripción directa a precios y resincronización |
| [internal/catalogo](internal/catalogo) | Clientes de validación de ms02 y ms03 |
| [internal/eventos](internal/eventos) | Relevo outbox, confirmaciones y consumo AMQP |
| [internal/pruebas](internal/pruebas), [postman](postman) | Dobles y colección de integración |

Se utilizan puertos/adaptadores, políticas intercambiables de acceso, índice derivado reconstruible y outbox transaccional. PostgreSQL es la fuente de verdad; Redis selecciona candidatas, pero no autoriza por sí solo el disparo.

```mermaid
flowchart LR
    G[inf01: identidad] --> A[API ms07]
    A --> D[(db01: bd_alertas)]
    A --> M[ms02: watchlist]
    A --> P[ms03: validar ticker]
    T[ms03: ticks] --> R[(db04: Pub/Sub)]
    R --> E[Evaluador]
    E --> I[(db05: ZSET)]
    E --> D
    D --> O[Relevo outbox]
    O --> Q[RabbitMQ /soporte]
    Q --> N[ms08: notificar]
    Q --> S[Consumidor de suscripción]
    S --> D
```

## 3. Configuración e instalación

### Variables y prerrequisitos

Requiere Go compatible con el módulo y PostgreSQL accesible. Redis de estado permite índice compartido; Redis de caché aporta ticks; RabbitMQ permite notificación y consumo de suscripciones. Los puertos de estas dependencias se definen en sus URL.

| Variable | Predeterminado / regla |
|---|---|
| `PUERTO` | `8080`; `make local` usa 8107 |
| `DATABASE_URL` | Obligatoria; base de aplicación `bd_alertas` |
| `REDIS_STATE_URL` | Vacío: índice en memoria, apropiado para una instancia local |
| `REDIS_CACHE_URL` | Vacío: no llegan ticks y no se evalúan reglas |
| `RABBITMQ_URL_SOPORTE` | Vacío: eventos quedan en outbox y no inicia consumidor AMQP |
| `ALERTAS_SOLO_PREMIUM` | `false`; `true` exige premium en alertas y watchlist |
| `ALERTAS_MAX_ACTIVAS` | `50`; configurable entre 1 y 1000 |
| `ALERTAS_ENFRIAMIENTO` | `15m`; duración positiva |
| `WATCHLIST_MAX` | `50`; configurable entre 1 y 500 |
| `MS03_URL` | `http://ms03:8080`; `no` omite validación externa de ticker |
| `MS02_URL` | `http://ms02:8000`; `no` omite validación de watchlist en local |
| `OUTBOX_INTERVALO` | `1s` |
| `TICKS_RESINCRONIZAR` | `30s` |
| `SALUD_TIEMPO_CHEQUEO` | `2s` por comprobación |
| `MS07_PG_PRUEBAS` | PostgreSQL desechable de pruebas |
| `RABBIT_URL_PRUEBAS` | RabbitMQ de pruebas |

La composición abre un pool PostgreSQL de ocho conexiones y aplica las migraciones embebidas de [internal/postgres/migraciones](internal/postgres/migraciones). Las URL Redis se validan sin incorporarlas al error, porque pueden contener secretos. Inyectar credenciales mediante configuración segura.

### Ejecución local

Desde la raíz, con PostgreSQL preparado. La variable de conexión debe haberse suministrado en la sesión:

```powershell
$env:DATABASE_URL = $env:MS07_LOCAL_DATABASE_URL
$env:PUERTO = '8107'
$env:MS02_URL = 'no'
$env:MS03_URL = 'no'
go run ./cmd/servidor
```

Este modo permite administrar reglas y watchlist sin validar catálogos. Sin las URL Redis y AMQP, el índice es local, no se evalúan ticks y los eventos no se publican. Para el flujo integrado:

```powershell
$env:MS02_URL = 'http://localhost:8000'
$env:MS03_URL = 'http://localhost:8113'
$env:REDIS_CACHE_URL = 'redis://localhost:6379/0'
$env:REDIS_STATE_URL = 'redis://localhost:6379/1'
$env:RABBITMQ_URL_SOPORTE = $env:MS07_LOCAL_AMQP_URL
go run ./cmd/servidor
```

La infraestructura debe preparar exchange, cola, bindings y permisos. Redis puede compartir servidor local con bases lógicas distintas; en producción se utiliza la separación db04/db05 del entorno.

### Docker

[Dockerfile](Dockerfile) compila con Go 1.25, `CGO_ENABLED=0`, rutas recortadas y símbolos reducidos. El binario se ejecuta en distroless Debian 12 como usuario no privilegiado, puerto 8080.

```powershell
docker build -t acciones-ud/ms07:local .
docker run -d --name ms07 -p 127.0.0.1:8107:8080 --env-file <archivo-env-seguro> acciones-ud/ms07:local
```

Configurar hosts accesibles desde la red Docker; `localhost` dentro del contenedor es el propio contenedor. Docker Desktop permite `host.docker.internal` para dependencias del host. El Compose operativo se gestiona desde inf04.

## 4. Funcionamiento y persistencia

### Reglas e índice

Una regla contiene propietario, ticker, dirección `SOBRE` o `BAJO`, umbral, recurrencia y estado. Los estados son `ACTIVA`, `PAUSADA` y `DISPARADA`. SOBRE se cumple con precio **mayor o igual** al umbral; BAJO, **menor o igual**.

El ticker se normaliza a mayúsculas y admite de uno a diez caracteres, letras y puntos, comenzando por letra. El umbral debe ser positivo, hasta 1 000 000 000 y con máximo cuatro decimales. Una regla no recurrente queda DISPARADA después de su primer aviso; una recurrente permanece activa y respeta enfriamiento. Reactivar una regla disparada se realiza con PATCH a `ACTIVA`.

Al crear una regla se consulta ms03. Si confirma que el ticker no existe, se rechaza; si falla la consulta, se acepta el símbolo de formato válido. Los límites de activas se comprueban de forma concurrente en PostgreSQL.

El índice db05 usa conjuntos ordenados `alertas:{ticker}:sobre` y `alertas:{ticker}:bajo`, con umbral como score. Se actualiza tras cambios y se reconstruye al iniciar o mediante operación administrativa. La comparación decimal final en PostgreSQL evita que el score flotante sea la decisión definitiva.

### Evaluación y disparo

1. El suscriptor escucha directamente `ticks.{ticker}` para símbolos con reglas activas.
2. Las suscripciones cambian tras modificaciones y se resincronizan cada treinta segundos.
3. Cada precio positivo consulta candidatas del índice con rangos de score.
4. Para cada candidata se bloquea la fila en PostgreSQL y se comprueban estado, condición decimal y enfriamiento.
5. Se inserta el disparo y su evento en la misma transacción; se actualiza la regla si corresponde.
6. El relevo publica el evento desde outbox y confirma la entrega antes de marcar publicación.

Dos evaluaciones concurrentes se serializan bajo bloqueo; para reglas recurrentes el enfriamiento persistente evita duplicados inmediatos. La caché de enfriamiento en memoria es un atajo, no la autoridad. La condición es de nivel de precio, no de cruce: una regla puede avisar en su primer tick elegible y una recurrente puede volver a avisar tras enfriamiento aunque siga del mismo lado.

```mermaid
sequenceDiagram
    participant T as Redis ticks
    participant E as Evaluador ms07
    participant I as Índice db05
    participant D as PostgreSQL
    participant Q as RabbitMQ
    T->>E: Precio de ticker
    E->>I: Buscar candidatas
    E->>D: Bloquear y comprobar regla
    E->>D: Disparo + cambio de estado + outbox
    E->>Q: AlertaDisparada
    Q-->>E: Confirmación
    E->>D: Marcar publicación
```

### Watchlist y suscripciones premium

La watchlist almacena una fila por usuario y ticker; no guarda cotizaciones. Agregar exige que ms02 confirme existencia y habilitación, salvo modo local sin catálogo. Si ms02 falla, responde 503. Repetir alta existente devuelve 200 y eliminar es idempotente con 204. El máximo se protege con bloqueo por usuario.

La política Abierta permite acceso a usuarios identificados; SoloPremium exige la marca confiable del gateway. Los cambios de suscripción se procesan con inbox y marca temporal por usuario: una cancelación inmediata pausa reglas activas y las marca como pausadas por sistema. La activación reanuda únicamente esas reglas, respetando máximo; no reanuda pausas manuales. Una cancelación al final del periodo no pausa inmediatamente. Los eventos antiguos o repetidos no revierten una actualización más reciente.

| Almacén | Contenido |
|---|---|
| `regla_alerta` | Configuración y marca `pausada_por_sistema` |
| `disparo_alerta` | Precio e instante de cada disparo; se elimina en cascada con su regla |
| `watchlist_accion` | Clave `(usuario_id, ticker)` y fecha |
| `outbox` | Payload JSONB e instantes de creación/publicación |
| `evento_procesado` | Deduplicación de suscripciones por evento |
| `suscripcion_usuario` | Último evento de suscripción aplicado |
| Redis db05 | Índice derivado reconstruible |
| Redis db04 | Mensajes de precio efímeros |

El último disparo y contador se derivan del historial. Las reglas y watchlist están normalizadas y protegidas por claves, referencias y restricciones de valores SQL.

## 5. Comunicación e integraciones

### Endpoints

Las rutas directas se publican a través de inf01 bajo `/api`. Los DTO y OpenAPI se generan desde [internal/api](internal/api).

| Método | Ruta | Comportamiento |
|---|---|---|
| GET | `/alertas` | Reglas propias, conteo, último aviso y límites |
| POST | `/alertas` | Crear regla activa; 201 |
| PATCH | `/alertas/{id}` | Cambiar dirección, umbral, recurrencia o estado |
| DELETE | `/alertas/{id}` | Eliminar regla e historial; 204 |
| GET | `/alertas/{id}/historial` | Hasta cien disparos recientes |
| POST | `/admin/alertas/reindexar` | Reconstruir índice; ADMINISTRADOR |
| GET | `/watchlist` | Lista propia y máximo |
| POST | `/watchlist/{ticker}` | Agregar; 201 nueva o 200 existente |
| DELETE | `/watchlist/{ticker}` | Quitar; 204 incluso si no estaba |
| GET | `/salud` | Política, tickers y dependencias |
| GET | `/docs/openapi.json` | Especificación |
| Navegador | `/docs/` | Swagger UI |

Ejemplo de regla:

```json
{"ticker":"AAPL","direccion":"SOBRE","umbral":"230.50","recurrente":false}
```

### Integraciones y eventos

| Componente | Interfaz |
|---|---|
| ms03 | `GET /cotizaciones/{ticker}` para confirmar ticker; timeout 3 s |
| ms02 | `GET /acciones/{ticker}` para watchlist habilitada; timeout 3 s |
| ms03 vía Redis db04 | `SUBSCRIBE ticks.{ticker}`; no requiere replay |
| ms11 vía RabbitMQ | `SuscripcionActivada`, `SuscripcionCancelada` en `ms07.eventos` de `/soporte` |
| ms08 vía RabbitMQ | Consumo de `AlertaDisparada` para notificación |

El evento de disparo utiliza el sobre común con identificador, tipo, versión, productor e instante y los datos de la regla cumplida. Se publica al exchange `acciones.eventos` de `/soporte`, routing key `AlertaDisparada`, `message_id` igual al identificador, persistencia y publisher confirms. La entrega es al menos una vez y el receptor debe deduplicar. La topología corresponde a infraestructura, no a declaraciones del servicio.

## 6. Seguridad y tolerancia a fallos

La identidad se obtiene de `X-Usuario-Id` y las cabeceras de roles/premium del gateway. ms07 no verifica JWT localmente; inf01 debe validarlo con ms01 y sustituir cabeceras del cliente. El puerto directo se restringe a redes confiables. Cada consulta/modificación utiliza propietario; una regla ajena responde como inexistente. Reindexar exige administrador y el acceso premium falla cerrado si falta su marca cuando está habilitado.

Las validaciones de límites, umbrales y estados se refuerzan con restricciones y bloqueos PostgreSQL. Los errores HTTP son JSON `{error, mensaje}`:

| HTTP | Casos |
|---|---|
| 400 | JSON, ticker, umbral o cambios inválidos |
| 401 | Identidad ausente/inválida |
| 403 | Premium requerido o permiso insuficiente |
| 404 | Regla inexistente o ajena |
| 409 | Máximo de activas o watchlist |
| 422 | Ticker inexistente o acción no habilitada |
| 503 | Catálogo watchlist no disponible o base crítica en salud |
| 500 | Error interno de operación |

Una caída del índice no elimina reglas, pero puede impedir evaluar o actualizar sus candidatas. Los cambios persistidos con fallo de indexación quedan registrados en logs y se recuperan reindexando. Sin db04 no se reciben precios; los ticks perdidos no se reproducen automáticamente. Sin RabbitMQ los avisos ya registrados esperan en outbox.

El relevo procesa lotes de cincuenta con intervalo predeterminado de un segundo. El consumidor tiene prefetch diez, tres intentos con espera inicial de 500 ms creciente y reconexión cada cinco segundos. Mensajes inválidos se rechazan hacia la DLQ configurada; el inbox permite reentrega de eventos válidos sin repetir sus efectos.

La ausencia de db05 elige índice en memoria al construir la aplicación; no representa una conmutación automática si un Redis ya configurado falla. Ese modo local no ofrece un índice compartido entre réplicas.

## 7. Pruebas, operación y mantenimiento

```powershell
go build ./...
go vet ./...
go test -p 1 -race -count=1 ./...
go test -p 1 -race -count=1 -coverpkg=./... -coverprofile=cobertura.out ./...
go tool cover -func=cobertura.out
```

[Makefile](Makefile) ofrece `make calidad` con build, vet, Staticcheck, golangci-lint y pruebas con umbral global del 80 %. Sus metas usan shell POSIX y `awk`; el detector de carreras requiere un toolchain compatible. `make bases` crea PostgreSQL y RabbitMQ desechables y `make integracion` inicia el servicio y ejecuta la colección Newman.

`MS07_PG_PRUEBAS` debe apuntar **solo a una base desechable**, porque las pruebas eliminan tablas. `RABBIT_URL_PRUEBAS` habilita las pruebas del publicador. Sin esas variables se omiten integraciones específicas. Se prueban reglas, concurrencia, índice, suscripciones premium, catálogos, API, watchlist, ticks y publicación.

CI utiliza PostgreSQL 18 Alpine y RabbitMQ 4 Alpine y ejecuta calidad. CD recrea el servicio y comprueba salud en 8107 del host. Referencias: [.github/workflows](.github/workflows) y [contratos.md](contratos.md).

```powershell
curl.exe -f http://localhost:8107/salud
docker logs --tail 100 ms07
```

La salud comprueba PostgreSQL y Redis configurados. Solo el fallo crítico db01 cambia HTTP a 503; otros errores marcan `degradado` con HTTP 200. Para inf02, la comprobación usa acumulación de outbox: más de cien pendientes marca error, no es un ping al bróker. Una dependencia sin URL se informa `sin_configurar`.

| Síntoma | Acción |
|---|---|
| No arranca | Revisar DATABASE_URL, permisos de migración y formato de variables |
| Regla no dispara | Revisar estado, condición inclusiva, ticks, índice y enfriamiento |
| No hay ticks | Verificar db04, suscripción directa y capacidad de streaming en ms03 |
| Cambio guardado no se evalúa | Revisar errores de db05 y reconstruir índice administrativamente |
| Avisos no llegan | Revisar outbox, publicación AMQP y consumo en ms08 |
| Premium deniega acceso | Verificar política y marca confiable reenviada por gateway |
| Watchlist no agrega | Confirmar ms02 y habilitación; no se acepta alta sin confirmación del catálogo |
| Regla recurrente vuelve a avisar sin cruce | Es evaluación de nivel tras enfriamiento, no detección de cruce |
| Historial desaparece al borrar | La eliminación de regla propaga a sus disparos por diseño |

Respaldar reglas, disparos, watchlist, outbox e inbox de suscripción. Reconstruir Redis desde PostgreSQL tras restaurar y comprobar las suscripciones de precios. Mantener retención compatible con deduplicación de eventos y validar cambios de política premium con el gateway y ms11. No exponer URL con credenciales en registros operativos.

Manual elaborado por lectura del código y configuración; no se ejecutaron instalaciones, migraciones ni pruebas.
