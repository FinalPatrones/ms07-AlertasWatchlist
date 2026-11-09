package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/eventos"
)

// Outbox implementa eventos.Pendientes sobre la tabla outbox de bd_alertas.
type Outbox struct {
	pool *pgxpool.Pool
}

// NuevoOutbox crea el adaptador.
func NuevoOutbox(pool *pgxpool.Pool) *Outbox { return &Outbox{pool: pool} }

var _ eventos.Pendientes = (*Outbox)(nil)

// Procesar toma hasta lote eventos pendientes con FOR UPDATE SKIP LOCKED (otra
// instancia no los toma a la vez), llama a publicar y, si publicar no falla, los
// marca publicados en la misma transacción. Si falla, quedan pendientes.
func (o *Outbox) Procesar(ctx context.Context, lote int, publicar func(context.Context, []eventos.Mensaje) error) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, o.pool, func(tx pgx.Tx) error {
		filas, err := tx.Query(ctx, `SELECT id, tipo, payload::text, creado_en FROM outbox
			WHERE publicado_en IS NULL ORDER BY creado_en, id LIMIT $1 FOR UPDATE SKIP LOCKED`, lote)
		if err != nil {
			return err
		}
		mensajes, err := pgx.CollectRows(filas, func(f pgx.CollectableRow) (eventos.Mensaje, error) {
			var (
				m       eventos.Mensaje
				payload string
			)
			err := f.Scan(&m.ID, &m.Tipo, &payload, &m.CreadoEn)
			m.Cuerpo = []byte(payload)
			return m, err
		})
		if err != nil || len(mensajes) == 0 {
			return err
		}
		if err := publicar(ctx, mensajes); err != nil {
			return err
		}
		ids := make([]any, 0, len(mensajes))
		for _, m := range mensajes {
			ids = append(ids, m.ID)
		}
		if _, err := tx.Exec(ctx, "UPDATE outbox SET publicado_en = now() WHERE id = ANY($1::uuid[])", ids); err != nil {
			return err
		}
		n = len(mensajes)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("outbox: %w", err)
	}
	return n, nil
}

// Pendientes cuenta los eventos sin publicar (para /salud).
func (o *Outbox) Pendientes(ctx context.Context) (int, error) {
	var n int
	err := o.pool.QueryRow(ctx, "SELECT count(*) FROM outbox WHERE publicado_en IS NULL").Scan(&n)
	return n, err
}
