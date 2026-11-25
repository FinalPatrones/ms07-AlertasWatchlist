package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

var _ alertas.RepositorioSuscripciones = (*Repositorio)(nil)

// AplicarSuscripcion implementa alertas.RepositorioSuscripciones en una transacción:
// inbox (evento_procesado), orden por usuario (suscripcion_usuario) y el cambio de
// las reglas.
func (p *Repositorio) AplicarSuscripcion(ctx context.Context, ev alertas.EventoSuscripcion, accion alertas.AccionPremium,
	en time.Time) (alertas.ResultadoSuscripcion, error) {
	var res alertas.ResultadoSuscripcion
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		res = alertas.ResultadoSuscripcion{}
		tag, err := tx.Exec(ctx, `INSERT INTO evento_procesado (event_id, tipo, procesado_en) VALUES ($1, $2, $3)
			ON CONFLICT (event_id) DO NOTHING`, ev.EventID, ev.Tipo, en)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			res.Repetido = true
			return nil
		}
		// Se queda con el evento más nuevo del usuario; si el guardado es más nuevo, no se aplica.
		tag, err = tx.Exec(ctx, `INSERT INTO suscripcion_usuario (usuario_id, ultimo_evento_en) VALUES ($1, $2)
			ON CONFLICT (usuario_id) DO UPDATE SET ultimo_evento_en = EXCLUDED.ultimo_evento_en
			WHERE suscripcion_usuario.ultimo_evento_en <= EXCLUDED.ultimo_evento_en`, ev.UsuarioID, ev.OcurridoEn)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			res.Antiguo = true
			return nil
		}
		var ids []uuid.UUID
		switch accion {
		case alertas.PausarReglas:
			ids, err = idsDe(tx.Query(ctx, `UPDATE regla_alerta SET estado = 'PAUSADA', pausada_por_sistema = true,
				actualizada_en = $2 WHERE usuario_id = $1 AND estado = 'ACTIVA' RETURNING id`, ev.UsuarioID, en))
		case alertas.ReanudarReglas:
			ids, err = p.reanudar(ctx, tx, ev.UsuarioID, en)
		}
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		filas, err := tx.Query(ctx, "SELECT "+columnasRegla+" FROM regla_alerta r WHERE r.id = ANY($1) ORDER BY r.creada_en", ids)
		if err != nil {
			return err
		}
		res.Cambiadas, err = pgx.CollectRows(filas, func(f pgx.CollectableRow) (alertas.Regla, error) { return escanearRegla(f) })
		return err
	})
	if err != nil {
		return alertas.ResultadoSuscripcion{}, fmt.Errorf("aplicar %s %s: %w", ev.Tipo, ev.EventID, err)
	}
	return res, nil
}

// reanudar vuelve a ACTIVA las reglas que pausó el sistema, las más antiguas
// primero y sin pasar el límite de activas del usuario (las que no caben siguen
// pausadas por el sistema y se reanudan con el siguiente evento o a mano).
func (p *Repositorio) reanudar(ctx context.Context, tx pgx.Tx, usuarioID uuid.UUID, en time.Time) ([]uuid.UUID, error) {
	activas, err := p.contarActivas(ctx, tx, usuarioID)
	if err != nil {
		return nil, err
	}
	cupo := p.maxActivas - activas
	if p.maxActivas <= 0 {
		cupo = 1 << 30
	}
	if cupo <= 0 {
		return nil, nil
	}
	return idsDe(tx.Query(ctx, `UPDATE regla_alerta SET estado = 'ACTIVA', pausada_por_sistema = false, actualizada_en = $2
		WHERE id IN (SELECT id FROM regla_alerta WHERE usuario_id = $1 AND pausada_por_sistema
			ORDER BY creada_en, id LIMIT $3)
		RETURNING id`, usuarioID, en, cupo))
}

func idsDe(filas pgx.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(filas, pgx.RowTo[uuid.UUID])
}
