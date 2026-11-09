// Package pruebas tiene dobles de los puertos de ms07 para las pruebas.
package pruebas

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

// Repositorio implementa alertas.Repositorio en memoria con las mismas reglas
// que el de PostgreSQL. Falla devuelve ese error en todas las operaciones.
type Repositorio struct {
	mu       sync.Mutex
	reglas   map[uuid.UUID]alertas.Regla
	disparos map[uuid.UUID][]alertas.Disparo
	Eventos  []alertas.EventoSalida
	Falla    error
}

// NuevoRepositorio crea el doble.
func NuevoRepositorio() *Repositorio {
	return &Repositorio{reglas: map[uuid.UUID]alertas.Regla{}, disparos: map[uuid.UUID][]alertas.Disparo{}}
}

var _ alertas.Repositorio = (*Repositorio)(nil)

func (m *Repositorio) activas(usuarioID uuid.UUID) int {
	n := 0
	for _, r := range m.reglas {
		if r.UsuarioID == usuarioID && r.Estado == alertas.Activa {
			n++
		}
	}
	return n
}

func (m *Repositorio) completar(r alertas.Regla) alertas.Regla {
	ds := m.disparos[r.ID]
	r.Disparos = len(ds)
	r.UltimoDisparoEn = nil
	if len(ds) > 0 {
		t := ds[len(ds)-1].OcurridoEn
		r.UltimoDisparoEn = &t
	}
	return r
}

// Crear implementa alertas.Repositorio.
func (m *Repositorio) Crear(_ context.Context, r alertas.Regla, maxActivas int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return m.Falla
	}
	if maxActivas > 0 && m.activas(r.UsuarioID) >= maxActivas {
		return alertas.ErrLimiteReglas
	}
	m.reglas[r.ID] = r
	return nil
}

// Listar implementa alertas.Repositorio.
func (m *Repositorio) Listar(_ context.Context, usuarioID uuid.UUID) ([]alertas.Regla, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return nil, m.Falla
	}
	var out []alertas.Regla
	for _, r := range m.reglas {
		if r.UsuarioID == usuarioID {
			out = append(out, m.completar(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreadaEn.After(out[j].CreadaEn) })
	return out, nil
}

// Obtener implementa alertas.Repositorio.
func (m *Repositorio) Obtener(_ context.Context, usuarioID, id uuid.UUID) (alertas.Regla, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return alertas.Regla{}, m.Falla
	}
	r, ok := m.reglas[id]
	if !ok || r.UsuarioID != usuarioID {
		return alertas.Regla{}, alertas.ErrNoEncontrada
	}
	return m.completar(r), nil
}

// Guardar implementa alertas.Repositorio.
func (m *Repositorio) Guardar(_ context.Context, r alertas.Regla, maxActivas int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return m.Falla
	}
	antes, ok := m.reglas[r.ID]
	if !ok || antes.UsuarioID != r.UsuarioID {
		return alertas.ErrNoEncontrada
	}
	if r.Estado == alertas.Activa && antes.Estado != alertas.Activa && maxActivas > 0 && m.activas(r.UsuarioID) >= maxActivas {
		return alertas.ErrLimiteReglas
	}
	m.reglas[r.ID] = r
	return nil
}

// Eliminar implementa alertas.Repositorio.
func (m *Repositorio) Eliminar(_ context.Context, usuarioID, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return m.Falla
	}
	r, ok := m.reglas[id]
	if !ok || r.UsuarioID != usuarioID {
		return alertas.ErrNoEncontrada
	}
	delete(m.reglas, id)
	delete(m.disparos, id)
	return nil
}

// Historial implementa alertas.Repositorio.
func (m *Repositorio) Historial(_ context.Context, _, id uuid.UUID, limite int) ([]alertas.Disparo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return nil, m.Falla
	}
	ds := m.disparos[id]
	out := make([]alertas.Disparo, 0, len(ds))
	for i := len(ds) - 1; i >= 0 && len(out) < limite; i-- {
		out = append(out, ds[i])
	}
	return out, nil
}

// Activas implementa alertas.Repositorio.
func (m *Repositorio) Activas(context.Context) ([]alertas.Regla, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return nil, m.Falla
	}
	var out []alertas.Regla
	for _, r := range m.reglas {
		if r.Estado == alertas.Activa {
			out = append(out, r)
		}
	}
	return out, nil
}

// TickersActivos implementa alertas.Repositorio.
func (m *Repositorio) TickersActivos(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Falla != nil {
		return nil, m.Falla
	}
	set := map[string]bool{}
	for _, r := range m.reglas {
		if r.Estado == alertas.Activa {
			set[r.Ticker] = true
		}
	}
	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out, nil
}

// Disparar implementa alertas.Repositorio.
func (m *Repositorio) Disparar(_ context.Context, id uuid.UUID, precio decimal.Decimal, en time.Time,
	enfriamiento time.Duration) (alertas.ResultadoDisparo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res alertas.ResultadoDisparo
	if m.Falla != nil {
		return res, m.Falla
	}
	r, ok := m.reglas[id]
	if !ok {
		return res, nil
	}
	r = m.completar(r)
	res.Existe, res.Regla = true, r
	if r.Estado != alertas.Activa || !r.Cumple(precio) {
		return res, nil
	}
	if r.Recurrente && r.UltimoDisparoEn != nil {
		hasta := r.UltimoDisparoEn.Add(enfriamiento)
		if en.Before(hasta) {
			res.EnfriamientoHasta = &hasta
			return res, nil
		}
	}
	d := alertas.Disparo{ID: uuid.New(), ReglaID: id, Precio: precio, OcurridoEn: en}
	m.disparos[id] = append(m.disparos[id], d)
	if !r.Recurrente {
		r.Estado = alertas.Disparada
	} else {
		hasta := en.Add(enfriamiento)
		res.EnfriamientoHasta = &hasta
	}
	guardada := r
	guardada.UltimoDisparoEn, guardada.Disparos = nil, 0
	m.reglas[id] = guardada
	ev, err := alertas.EventoAlertaDisparada(r, d)
	if err != nil {
		return res, err
	}
	m.Eventos = append(m.Eventos, ev)
	res.Disparada, res.Regla = true, m.completar(r)
	return res, nil
}

// Catalogo implementa alertas.Catalogo: Desconocidos dan ErrTickerNoEncontrado y
// Falla simula que ms03 no responde.
type Catalogo struct {
	Desconocidos map[string]bool
	Falla        error
}

// Existe implementa alertas.Catalogo.
func (c Catalogo) Existe(_ context.Context, ticker string) error {
	if c.Falla != nil {
		return c.Falla
	}
	if c.Desconocidos[ticker] {
		return alertas.ErrTickerNoEncontrado
	}
	return nil
}

// ErrFalla es un error genérico de infraestructura.
var ErrFalla = errors.New("falla simulada")
