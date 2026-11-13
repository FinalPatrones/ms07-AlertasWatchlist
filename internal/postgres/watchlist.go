package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

// Watchlist implementa watchlist.Repositorio sobre watchlist_accion (db01).
type Watchlist struct {
	pool *pgxpool.Pool
}

// NuevaWatchlist crea el repositorio.
func NuevaWatchlist(pool *pgxpool.Pool) *Watchlist { return &Watchlist{pool: pool} }

var _ watchlist.Repositorio = (*Watchlist)(nil)

// Listar implementa watchlist.Repositorio.
func (w *Watchlist) Listar(ctx context.Context, usuarioID uuid.UUID) ([]watchlist.Item, error) {
	filas, err := w.pool.Query(ctx, `SELECT ticker, agregada_en FROM watchlist_accion
		WHERE usuario_id = $1 ORDER BY agregada_en DESC, ticker`, usuarioID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(filas, func(f pgx.CollectableRow) (watchlist.Item, error) {
		var it watchlist.Item
		err := f.Scan(&it.Ticker, &it.AgregadaEn)
		return it, err
	})
}

// Agregar implementa watchlist.Repositorio. El candado por usuario evita que dos
// altas simultáneas pasen el límite.
func (w *Watchlist) Agregar(ctx context.Context, usuarioID uuid.UUID, item watchlist.Item, tope int) (watchlist.Item, bool, error) {
	var (
		guardado watchlist.Item
		creado   bool
	)
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('watchlist:' || $1::text, 0))", usuarioID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, "SELECT ticker, agregada_en FROM watchlist_accion WHERE usuario_id = $1 AND ticker = $2",
			usuarioID, item.Ticker).Scan(&guardado.Ticker, &guardado.AgregadaEn)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM watchlist_accion WHERE usuario_id = $1", usuarioID).Scan(&n); err != nil {
			return err
		}
		if tope > 0 && n >= tope {
			return watchlist.ErrLimite
		}
		if _, err := tx.Exec(ctx, "INSERT INTO watchlist_accion (usuario_id, ticker, agregada_en) VALUES ($1, $2, $3)",
			usuarioID, item.Ticker, item.AgregadaEn); err != nil {
			return err
		}
		guardado, creado = item, true
		return nil
	})
	if err != nil {
		return watchlist.Item{}, false, err
	}
	return guardado, creado, nil
}

// Quitar implementa watchlist.Repositorio.
func (w *Watchlist) Quitar(ctx context.Context, usuarioID uuid.UUID, ticker string) (bool, error) {
	res, err := w.pool.Exec(ctx, "DELETE FROM watchlist_accion WHERE usuario_id = $1 AND ticker = $2", usuarioID, ticker)
	if err != nil {
		return false, err
	}
	return res.RowsAffected() == 1, nil
}
