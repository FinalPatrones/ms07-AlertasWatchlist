// Package ticks escucha los precios en tiempo real de ms03 (db04, Pub/Sub
// ticks.{ticker}) para los tickers con reglas activas y los pasa al dominio.
//
// Se suscribe con SUBSCRIBE (no PSUBSCRIBE) canal por canal: ms03 decide qué
// tickers transmitir con PUBSUB CHANNELS, así que la suscripción de ms07 es la
// que le pide a ms03 el precio de ese ticker (contrato de ms03).
package ticks

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
)

// Prefijo de los canales de ms03.
const Prefijo = "ticks."

// Tick es lo que ms07 usa del mensaje de ms03 (versión 1).
type Tick struct {
	Ticker string          `json:"ticker"`
	Precio decimal.Decimal `json:"precio"`
}

// Procesador evalúa las reglas de un ticker con un precio.
type Procesador interface {
	ProcesarTick(ctx context.Context, ticker string, precio decimal.Decimal) (int, error)
}

// FuenteTickers devuelve los tickers que hay que escuchar (los de reglas activas).
type FuenteTickers func(ctx context.Context) ([]string, error)

// Suscriptor mantiene las suscripciones de db04 al día con las reglas activas.
type Suscriptor struct {
	cliente   redis.UniversalClient
	proc      Procesador
	fuente    FuenteTickers
	intervalo time.Duration
	log       *slog.Logger
	avisos    chan struct{}

	mu       sync.Mutex
	actuales map[string]bool
}

// NuevoSuscriptor crea el suscriptor; intervalo es cada cuánto se resincroniza
// aunque nadie avise (otra instancia pudo cambiar las reglas).
func NuevoSuscriptor(c redis.UniversalClient, p Procesador, f FuenteTickers, intervalo time.Duration, log *slog.Logger) *Suscriptor {
	return &Suscriptor{cliente: c, proc: p, fuente: f, intervalo: intervalo, log: log,
		avisos: make(chan struct{}, 1), actuales: map[string]bool{}}
}

// Avisar pide una resincronización (sin bloquear).
func (s *Suscriptor) Avisar() {
	select {
	case s.avisos <- struct{}{}:
	default:
	}
}

// Tickers devuelve los tickers suscritos (para /salud).
func (s *Suscriptor) Tickers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.actuales))
	for t := range s.actuales {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// Correr escucha hasta que se cancele el contexto. go-redis reconecta y
// vuelve a suscribir solo si db04 se cae.
func (s *Suscriptor) Correr(ctx context.Context) {
	ps := s.cliente.Subscribe(ctx)
	defer func() { _ = ps.Close() }()
	mensajes := ps.Channel()
	s.sincronizar(ctx, ps)
	reloj := time.NewTicker(s.intervalo)
	defer reloj.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-reloj.C:
			s.sincronizar(ctx, ps)
		case <-s.avisos:
			s.sincronizar(ctx, ps)
		case m, ok := <-mensajes:
			if !ok {
				return
			}
			s.Manejar(ctx, m.Channel, m.Payload)
		}
	}
}

// Manejar procesa un mensaje de ticks.{ticker}.
func (s *Suscriptor) Manejar(ctx context.Context, canal, payload string) {
	var t Tick
	if err := json.Unmarshal([]byte(payload), &t); err != nil {
		s.log.Warn("tick inválido", "canal", canal, "error", err)
		return
	}
	ticker := strings.TrimPrefix(canal, Prefijo)
	if t.Ticker != "" && !strings.EqualFold(t.Ticker, ticker) {
		s.log.Warn("tick de otro ticker en el canal", "canal", canal, "ticker", t.Ticker)
		return
	}
	if _, err := s.proc.ProcesarTick(ctx, ticker, t.Precio); err != nil {
		s.log.Warn("no se pudo evaluar el tick", "ticker", ticker, "error", err)
	}
}

// suscripcion es lo que usa sincronizar de *redis.PubSub.
type suscripcion interface {
	Subscribe(ctx context.Context, canales ...string) error
	Unsubscribe(ctx context.Context, canales ...string) error
}

func (s *Suscriptor) sincronizar(ctx context.Context, ps suscripcion) {
	if err := s.Sincronizar(ctx, ps); err != nil {
		s.log.Warn("no se pudieron sincronizar las suscripciones de ticks", "error", err)
	}
}

// Sincronizar suscribe los tickers nuevos y quita los que ya no tienen reglas.
func (s *Suscriptor) Sincronizar(ctx context.Context, ps suscripcion) error {
	tickers, err := s.fuente(ctx)
	if err != nil {
		return fmt.Errorf("leer los tickers activos: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	deseados := map[string]bool{}
	var nuevos, viejos []string
	for _, t := range tickers {
		deseados[t] = true
		if !s.actuales[t] {
			nuevos = append(nuevos, Prefijo+t)
		}
	}
	for t := range s.actuales {
		if !deseados[t] {
			viejos = append(viejos, Prefijo+t)
		}
	}
	if len(nuevos) > 0 {
		if err := ps.Subscribe(ctx, nuevos...); err != nil {
			return fmt.Errorf("suscribir: %w", err)
		}
	}
	if len(viejos) > 0 {
		if err := ps.Unsubscribe(ctx, viejos...); err != nil {
			return fmt.Errorf("cancelar suscripción: %w", err)
		}
	}
	if len(nuevos)+len(viejos) > 0 {
		s.log.Info("suscripciones de ticks actualizadas", "tickers", len(deseados), "nuevos", len(nuevos), "quitados", len(viejos))
	}
	s.actuales = deseados
	return nil
}
