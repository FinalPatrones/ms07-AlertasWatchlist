package pruebas

import (
	"context"
	"sort"
	"sync"

	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

// Watchlist implementa watchlist.Repositorio en memoria con las mismas reglas
// que el de PostgreSQL. Falla devuelve ese error en todas las operaciones.
type Watchlist struct {
	mu    sync.Mutex
	items map[uuid.UUID]map[string]watchlist.Item
	Falla error
}

// NuevaWatchlist crea el doble.
func NuevaWatchlist() *Watchlist {
	return &Watchlist{items: map[uuid.UUID]map[string]watchlist.Item{}}
}

var _ watchlist.Repositorio = (*Watchlist)(nil)

// Listar implementa watchlist.Repositorio.
func (w *Watchlist) Listar(_ context.Context, usuarioID uuid.UUID) ([]watchlist.Item, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.Falla != nil {
		return nil, w.Falla
	}
	out := make([]watchlist.Item, 0, len(w.items[usuarioID]))
	for _, it := range w.items[usuarioID] {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AgregadaEn.Equal(out[j].AgregadaEn) {
			return out[i].Ticker < out[j].Ticker
		}
		return out[i].AgregadaEn.After(out[j].AgregadaEn)
	})
	return out, nil
}

// Agregar implementa watchlist.Repositorio.
func (w *Watchlist) Agregar(_ context.Context, usuarioID uuid.UUID, item watchlist.Item, tope int) (watchlist.Item, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.Falla != nil {
		return watchlist.Item{}, false, w.Falla
	}
	lista := w.items[usuarioID]
	if lista == nil {
		lista = map[string]watchlist.Item{}
		w.items[usuarioID] = lista
	}
	if existente, ok := lista[item.Ticker]; ok {
		return existente, false, nil
	}
	if tope > 0 && len(lista) >= tope {
		return watchlist.Item{}, false, watchlist.ErrLimite
	}
	lista[item.Ticker] = item
	return item, true, nil
}

// Quitar implementa watchlist.Repositorio.
func (w *Watchlist) Quitar(_ context.Context, usuarioID uuid.UUID, ticker string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.Falla != nil {
		return false, w.Falla
	}
	if _, ok := w.items[usuarioID][ticker]; !ok {
		return false, nil
	}
	delete(w.items[usuarioID], ticker)
	return true, nil
}

// CatalogoMS02 implementa watchlist.Catalogo: Desconocidos dan
// ErrTickerNoEncontrado, Deshabilitados ErrTickerNoHabilitado y Falla simula que
// ms02 no responde.
type CatalogoMS02 struct {
	Desconocidos   map[string]bool
	Deshabilitados map[string]bool
	Falla          error
}

// Habilitada implementa watchlist.Catalogo.
func (c CatalogoMS02) Habilitada(_ context.Context, ticker string) error {
	switch {
	case c.Falla != nil:
		return c.Falla
	case c.Desconocidos[ticker]:
		return watchlist.ErrTickerNoEncontrado
	case c.Deshabilitados[ticker]:
		return watchlist.ErrTickerNoHabilitado
	}
	return nil
}
