// Package postgres es el adaptador de db01 (bd_alertas): migraciones, reglas,
// disparos y outbox.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

//go:embed migraciones/*.sql
var migraciones embed.FS

// candadoMigraciones serializa las migraciones entre instancias (pg_advisory_xact_lock).
const candadoMigraciones = 7_070_001

// Conectar abre el pool y aplica las migraciones pendientes.
func Conectar(ctx context.Context, url string, maxConexiones int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// No se incluye la URL: lleva la contraseña.
		return nil, errors.New("DATABASE_URL no es una URL de PostgreSQL válida")
	}
	if maxConexiones > 0 {
		cfg.MaxConns = maxConexiones
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("abrir el pool de db01: %w", err)
	}
	if err := Migrar(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Migrar aplica en orden los archivos NNN_*.sql que falten.
func Migrar(ctx context.Context, pool *pgxpool.Pool) error {
	archivos, err := fs.Glob(migraciones, "migraciones/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(archivos)
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", candadoMigraciones); err != nil {
			return fmt.Errorf("bloquear las migraciones: %w", err)
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS esquema_version (
			version integer PRIMARY KEY, aplicada_en timestamptz NOT NULL DEFAULT now())`); err != nil {
			return fmt.Errorf("crear esquema_version: %w", err)
		}
		for _, archivo := range archivos {
			nombre := strings.TrimPrefix(archivo, "migraciones/")
			version, err := strconv.Atoi(strings.SplitN(nombre, "_", 2)[0])
			if err != nil {
				return fmt.Errorf("migración sin número: %s", nombre)
			}
			var aplicada bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM esquema_version WHERE version = $1)", version).
				Scan(&aplicada); err != nil {
				return err
			}
			if aplicada {
				continue
			}
			sql, err := migraciones.ReadFile(archivo)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migración %s: %w", nombre, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO esquema_version (version) VALUES ($1)", version); err != nil {
				return err
			}
		}
		return nil
	})
}

// Repositorio implementa alertas.Repositorio sobre pgx.
type Repositorio struct {
	pool *pgxpool.Pool
	// maxActivas limita las reglas que se reanudan al volver a ser premium (0 = sin límite).
	maxActivas int
}

// NuevoRepositorio crea el repositorio.
func NuevoRepositorio(pool *pgxpool.Pool) *Repositorio { return &Repositorio{pool: pool} }

// ConMaxActivas fija el límite de reglas activas que respeta AplicarSuscripcion.
func (p *Repositorio) ConMaxActivas(n int) *Repositorio {
	p.maxActivas = n
	return p
}

var _ alertas.Repositorio = (*Repositorio)(nil)

// columnasRegla incluye el último disparo y el conteo calculados desde disparo_alerta.
const columnasRegla = `r.id, r.usuario_id, r.ticker, r.direccion, r.umbral, r.recurrente, r.estado,
	r.creada_en, r.actualizada_en,
	(SELECT max(d.ocurrido_en) FROM disparo_alerta d WHERE d.regla_id = r.id),
	(SELECT count(*) FROM disparo_alerta d WHERE d.regla_id = r.id)`

func escanearRegla(fila pgx.Row) (alertas.Regla, error) {
	var (
		r         alertas.Regla
		direccion string
		estado    string
		umbral    decimal.Decimal
		disparos  int64
	)
	err := fila.Scan(&r.ID, &r.UsuarioID, &r.Ticker, &direccion, &umbral, &r.Recurrente, &estado,
		&r.CreadaEn, &r.ActualizadaEn, &r.UltimoDisparoEn, &disparos)
	if err != nil {
		return r, err
	}
	r.Direccion, r.Estado, r.Umbral, r.Disparos = alertas.Direccion(direccion), alertas.Estado(estado), umbral, int(disparos)
	return r, nil
}

func (p *Repositorio) contarActivas(ctx context.Context, tx pgx.Tx, usuarioID uuid.UUID) (int, error) {
	// Bloquea las activas del usuario para que dos altas simultáneas no pasen el límite.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))", usuarioID); err != nil {
		return 0, err
	}
	var n int
	err := tx.QueryRow(ctx, "SELECT count(*) FROM regla_alerta WHERE usuario_id = $1 AND estado = 'ACTIVA'", usuarioID).Scan(&n)
	return n, err
}

// Crear implementa alertas.Repositorio.
func (p *Repositorio) Crear(ctx context.Context, r alertas.Regla, maxActivas int) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		n, err := p.contarActivas(ctx, tx, r.UsuarioID)
		if err != nil {
			return err
		}
		if maxActivas > 0 && n >= maxActivas {
			return alertas.ErrLimiteReglas
		}
		_, err = tx.Exec(ctx, `INSERT INTO regla_alerta
			(id, usuario_id, ticker, direccion, umbral, recurrente, estado, creada_en, actualizada_en)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			r.ID, r.UsuarioID, r.Ticker, string(r.Direccion), r.Umbral, r.Recurrente, string(r.Estado), r.CreadaEn, r.ActualizadaEn)
		return err
	})
}

// Listar implementa alertas.Repositorio.
func (p *Repositorio) Listar(ctx context.Context, usuarioID uuid.UUID) ([]alertas.Regla, error) {
	filas, err := p.pool.Query(ctx, "SELECT "+columnasRegla+
		" FROM regla_alerta r WHERE r.usuario_id = $1 ORDER BY r.creada_en DESC, r.id", usuarioID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(filas, func(f pgx.CollectableRow) (alertas.Regla, error) { return escanearRegla(f) })
}

// Obtener implementa alertas.Repositorio.
func (p *Repositorio) Obtener(ctx context.Context, usuarioID, id uuid.UUID) (alertas.Regla, error) {
	r, err := escanearRegla(p.pool.QueryRow(ctx, "SELECT "+columnasRegla+
		" FROM regla_alerta r WHERE r.id = $1 AND r.usuario_id = $2", id, usuarioID))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, alertas.ErrNoEncontrada
	}
	return r, err
}

// Guardar implementa alertas.Repositorio.
func (p *Repositorio) Guardar(ctx context.Context, r alertas.Regla, maxActivas int) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var estadoAnterior string
		err := tx.QueryRow(ctx, "SELECT estado FROM regla_alerta WHERE id = $1 AND usuario_id = $2 FOR UPDATE",
			r.ID, r.UsuarioID).Scan(&estadoAnterior)
		if errors.Is(err, pgx.ErrNoRows) {
			return alertas.ErrNoEncontrada
		}
		if err != nil {
			return err
		}
		if r.Estado == alertas.Activa && estadoAnterior != string(alertas.Activa) && maxActivas > 0 {
			n, err := p.contarActivas(ctx, tx, r.UsuarioID)
			if err != nil {
				return err
			}
			if n >= maxActivas {
				return alertas.ErrLimiteReglas
			}
		}
		// Un cambio del usuario gana sobre la pausa del sistema: la regla ya no se
		// reanuda sola al volver a ser premium.
		_, err = tx.Exec(ctx, `UPDATE regla_alerta SET direccion = $3, umbral = $4, recurrente = $5, estado = $6,
			actualizada_en = $7, pausada_por_sistema = false WHERE id = $1 AND usuario_id = $2`,
			r.ID, r.UsuarioID, string(r.Direccion), r.Umbral, r.Recurrente, string(r.Estado), r.ActualizadaEn)
		return err
	})
}

// Eliminar implementa alertas.Repositorio.
func (p *Repositorio) Eliminar(ctx context.Context, usuarioID, id uuid.UUID) error {
	tag, err := p.pool.Exec(ctx, "DELETE FROM regla_alerta WHERE id = $1 AND usuario_id = $2", id, usuarioID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return alertas.ErrNoEncontrada
	}
	return nil
}

// Historial implementa alertas.Repositorio.
func (p *Repositorio) Historial(ctx context.Context, usuarioID, id uuid.UUID, limite int) ([]alertas.Disparo, error) {
	filas, err := p.pool.Query(ctx, `SELECT d.id, d.regla_id, d.precio, d.ocurrido_en
		FROM disparo_alerta d JOIN regla_alerta r ON r.id = d.regla_id
		WHERE d.regla_id = $1 AND r.usuario_id = $2 ORDER BY d.ocurrido_en DESC LIMIT $3`, id, usuarioID, limite)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(filas, func(f pgx.CollectableRow) (alertas.Disparo, error) {
		var d alertas.Disparo
		err := f.Scan(&d.ID, &d.ReglaID, &d.Precio, &d.OcurridoEn)
		return d, err
	})
}

// Activas implementa alertas.Repositorio.
func (p *Repositorio) Activas(ctx context.Context) ([]alertas.Regla, error) {
	filas, err := p.pool.Query(ctx, "SELECT "+columnasRegla+" FROM regla_alerta r WHERE r.estado = 'ACTIVA'")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(filas, func(f pgx.CollectableRow) (alertas.Regla, error) { return escanearRegla(f) })
}

// TickersActivos implementa alertas.Repositorio.
func (p *Repositorio) TickersActivos(ctx context.Context) ([]string, error) {
	filas, err := p.pool.Query(ctx, "SELECT DISTINCT ticker FROM regla_alerta WHERE estado = 'ACTIVA' ORDER BY 1")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(filas, pgx.RowTo[string])
}

// Disparar implementa alertas.Repositorio.
func (p *Repositorio) Disparar(ctx context.Context, id uuid.UUID, precio decimal.Decimal, en time.Time,
	enfriamiento time.Duration) (alertas.ResultadoDisparo, error) {
	var res alertas.ResultadoDisparo
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		r, err := escanearRegla(tx.QueryRow(ctx, "SELECT "+columnasRegla+" FROM regla_alerta r WHERE r.id = $1 FOR UPDATE", id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		res.Existe, res.Regla = true, r
		if r.Estado != alertas.Activa || !r.Cumple(precio) {
			return nil
		}
		if r.Recurrente && r.UltimoDisparoEn != nil {
			hasta := r.UltimoDisparoEn.Add(enfriamiento)
			if en.Before(hasta) {
				res.EnfriamientoHasta = &hasta
				return nil
			}
		}
		d := alertas.Disparo{ID: uuid.New(), ReglaID: r.ID, Precio: precio.Round(alertas.DecimalesUmbral), OcurridoEn: en}
		if _, err := tx.Exec(ctx, "INSERT INTO disparo_alerta (id, regla_id, precio, ocurrido_en) VALUES ($1, $2, $3, $4)",
			d.ID, d.ReglaID, d.Precio, d.OcurridoEn); err != nil {
			return err
		}
		if !r.Recurrente {
			r.Estado = alertas.Disparada
			r.ActualizadaEn = en
			if _, err := tx.Exec(ctx, "UPDATE regla_alerta SET estado = 'DISPARADA', actualizada_en = $2 WHERE id = $1",
				r.ID, en); err != nil {
				return err
			}
		} else {
			hasta := en.Add(enfriamiento)
			res.EnfriamientoHasta = &hasta
		}
		r.UltimoDisparoEn = &d.OcurridoEn
		r.Disparos++
		evento, err := alertas.EventoAlertaDisparada(r, d)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO outbox (id, tipo, payload, creado_en) VALUES ($1, $2, $3, $4)",
			evento.ID, evento.Tipo, evento.Payload, evento.CreadoEn); err != nil {
			return err
		}
		res.Disparada, res.Regla = true, r
		return nil
	})
	if err != nil {
		return alertas.ResultadoDisparo{}, fmt.Errorf("disparar la regla %s: %w", id, err)
	}
	return res, nil
}
