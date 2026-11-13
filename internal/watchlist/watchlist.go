// Package watchlist es la lista de acciones que sigue un usuario premium (RF-17,
// HU-45, AUD-168). No conoce HTTP ni PostgreSQL: usa los puertos Repositorio y
// Catalogo. El precio y el nombre de cada acción los pone el frontend con ms03 y
// ms02; aquí solo vive qué tickers sigue cada usuario.
package watchlist

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

// MaxPorUsuarioPorDefecto limita las acciones de la lista de un usuario.
const MaxPorUsuarioPorDefecto = 50

// Errores del dominio. La API los traduce a códigos HTTP.
var (
	// ErrLimite: la lista ya tiene el máximo de acciones.
	ErrLimite = errors.New("límite de la watchlist")
	// ErrTickerNoEncontrado: ms02 no tiene esa acción en su catálogo.
	ErrTickerNoEncontrado = errors.New("ticker no encontrado en ms02")
	// ErrTickerNoHabilitado: la acción existe en ms02 pero está deshabilitada.
	ErrTickerNoHabilitado = errors.New("ticker no habilitado en ms02")
	// ErrCatalogoNoDisponible: ms02 no respondió; no se agrega sin validar.
	ErrCatalogoNoDisponible = errors.New("ms02 no disponible")
)

// Item es una acción de la lista de un usuario.
type Item struct {
	Ticker     string
	AgregadaEn time.Time
}

// Repositorio guarda las listas (db01, bd_alertas).
type Repositorio interface {
	// Listar devuelve la lista del usuario, la más reciente primero.
	Listar(ctx context.Context, usuarioID uuid.UUID) ([]Item, error)
	// Agregar guarda el ticker si el usuario tiene menos de tope acciones. Si ya
	// estaba, no cambia nada y devuelve creado=false con el item existente.
	Agregar(ctx context.Context, usuarioID uuid.UUID, item Item, tope int) (Item, bool, error)
	// Quitar borra el ticker; existia=false si no estaba.
	Quitar(ctx context.Context, usuarioID uuid.UUID, ticker string) (bool, error)
}

// Catalogo confirma con ms02 que la acción existe y está habilitada.
type Catalogo interface {
	// Habilitada devuelve nil, ErrTickerNoEncontrado, ErrTickerNoHabilitado o un
	// error de red (que el servicio convierte en ErrCatalogoNoDisponible).
	Habilitada(ctx context.Context, ticker string) error
}

// Servicio son los casos de uso de la watchlist.
type Servicio struct {
	repo     Repositorio
	catalogo Catalogo
	max      int
	ahora    func() time.Time
}

// NuevoServicio arma el servicio. catalogo puede ser nil (no se valida contra
// ms02; solo para pruebas locales con MS02_URL=no). tope <= 0 usa el valor por
// defecto.
func NuevoServicio(repo Repositorio, catalogo Catalogo, tope int) *Servicio {
	if tope <= 0 {
		tope = MaxPorUsuarioPorDefecto
	}
	return &Servicio{repo: repo, catalogo: catalogo, max: tope, ahora: time.Now}
}

// ConReloj cambia la hora (pruebas).
func (s *Servicio) ConReloj(f func() time.Time) *Servicio {
	s.ahora = f
	return s
}

// Maximo es el tope de acciones por usuario.
func (s *Servicio) Maximo() int { return s.max }

// Listar devuelve la lista del usuario.
func (s *Servicio) Listar(ctx context.Context, usuarioID uuid.UUID) ([]Item, error) {
	return s.repo.Listar(ctx, usuarioID)
}

// Agregar valida el ticker (formato y ms02) y lo suma a la lista. Agregar dos
// veces el mismo ticker no es un error: devuelve creado=false.
func (s *Servicio) Agregar(ctx context.Context, usuarioID uuid.UUID, crudo string) (Item, bool, error) {
	ticker, err := alertas.NormalizarTicker(crudo)
	if err != nil {
		return Item{}, false, err
	}
	if s.catalogo != nil {
		if err := s.catalogo.Habilitada(ctx, ticker); err != nil {
			if errors.Is(err, ErrTickerNoEncontrado) || errors.Is(err, ErrTickerNoHabilitado) {
				return Item{}, false, err
			}
			// Regla de AUD-168: el ticker debe estar habilitado en ms02. Sin
			// respuesta de ms02 no se puede confirmar, así que no se agrega.
			return Item{}, false, errors.Join(ErrCatalogoNoDisponible, err)
		}
	}
	return s.repo.Agregar(ctx, usuarioID, Item{Ticker: ticker, AgregadaEn: s.ahora().UTC()}, s.max)
}

// Quitar saca el ticker de la lista. Quitar uno que no está no es un error
// (DELETE idempotente); el formato sí se valida.
func (s *Servicio) Quitar(ctx context.Context, usuarioID uuid.UUID, crudo string) (bool, error) {
	ticker, err := alertas.NormalizarTicker(crudo)
	if err != nil {
		return false, err
	}
	return s.repo.Quitar(ctx, usuarioID, ticker)
}
