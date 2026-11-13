-- ms07 · watchlist (AUD-168, RF-17). Acciones que sigue cada usuario premium. La
-- clave natural (usuario, ticker) evita duplicados; el nombre de la empresa y el
-- precio no se guardan aquí (son de ms02 y ms03).

CREATE TABLE watchlist_accion (
    usuario_id  uuid        NOT NULL,
    ticker      varchar(10) NOT NULL CHECK (ticker ~ '^[A-Z][A-Z.]{0,9}$'),
    agregada_en timestamptz NOT NULL,
    PRIMARY KEY (usuario_id, ticker)
);

CREATE INDEX watchlist_accion_usuario ON watchlist_accion (usuario_id, agregada_en DESC);
