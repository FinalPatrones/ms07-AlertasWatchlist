-- ms07 · reglas pausadas por fin de la suscripción premium (ms11, E20/E21).
-- pausada_por_sistema distingue la pausa de ms07 (el usuario dejó de ser premium)
-- de la que hizo el usuario: al volver a pagar solo se reanudan las primeras.

ALTER TABLE regla_alerta ADD COLUMN pausada_por_sistema boolean NOT NULL DEFAULT false;

CREATE INDEX regla_alerta_pausadas_sistema ON regla_alerta (usuario_id) WHERE pausada_por_sistema;

-- Inbox: cada evento de ms07.eventos se aplica una sola vez (RabbitMQ entrega al
-- menos una vez).
CREATE TABLE evento_procesado (
    event_id     uuid        PRIMARY KEY,
    tipo         varchar(60) NOT NULL,
    procesado_en timestamptz NOT NULL
);

-- Último evento de suscripción aplicado por usuario: uno más viejo que llegue
-- después (reintento, shovel) se descarta y no deshace el más nuevo.
CREATE TABLE suscripcion_usuario (
    usuario_id       uuid        PRIMARY KEY,
    ultimo_evento_en timestamptz NOT NULL
);
