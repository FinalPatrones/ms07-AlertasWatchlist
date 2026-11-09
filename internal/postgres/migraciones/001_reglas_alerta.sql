-- ms07 · bd_alertas (db01). Fuente de verdad de las reglas; el índice de db05 se
-- reconstruye desde aquí. 3FN: el último disparo y el conteo se calculan desde
-- disparo_alerta, no se guardan en la regla.

CREATE TABLE regla_alerta (
    id             uuid          PRIMARY KEY,
    usuario_id     uuid          NOT NULL,
    ticker         varchar(10)   NOT NULL CHECK (ticker ~ '^[A-Z][A-Z.]{0,9}$'),
    direccion      varchar(5)    NOT NULL CHECK (direccion IN ('SOBRE', 'BAJO')),
    umbral         numeric(18,4) NOT NULL CHECK (umbral > 0),
    recurrente     boolean       NOT NULL DEFAULT false,
    estado         varchar(10)   NOT NULL CHECK (estado IN ('ACTIVA', 'PAUSADA', 'DISPARADA')),
    creada_en      timestamptz   NOT NULL,
    actualizada_en timestamptz   NOT NULL
);

CREATE INDEX regla_alerta_usuario ON regla_alerta (usuario_id, creada_en DESC);
CREATE INDEX regla_alerta_activas ON regla_alerta (ticker) WHERE estado = 'ACTIVA';

CREATE TABLE disparo_alerta (
    id          uuid          PRIMARY KEY,
    regla_id    uuid          NOT NULL REFERENCES regla_alerta (id) ON DELETE CASCADE,
    precio      numeric(18,4) NOT NULL CHECK (precio > 0),
    ocurrido_en timestamptz   NOT NULL
);

CREATE INDEX disparo_alerta_regla ON disparo_alerta (regla_id, ocurrido_en DESC);

-- Outbox transaccional: el evento se escribe en la misma transacción que el
-- disparo y el publicador lo lleva a inf02 (/soporte) con publisher confirms.
CREATE TABLE outbox (
    id           uuid        PRIMARY KEY,
    tipo         varchar(60) NOT NULL,
    payload      jsonb       NOT NULL,
    creado_en    timestamptz NOT NULL,
    publicado_en timestamptz
);

CREATE INDEX outbox_pendientes ON outbox (creado_en) WHERE publicado_en IS NULL;
