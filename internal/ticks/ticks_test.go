package ticks

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
)

type procesadorFalso struct {
	mu     sync.Mutex
	vistos []string
	falla  error
}

func (p *procesadorFalso) ProcesarTick(_ context.Context, ticker string, precio decimal.Decimal) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.vistos = append(p.vistos, ticker+"="+precio.String())
	return 0, p.falla
}

func (p *procesadorFalso) lista() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.vistos...)
}

var silencio = slog.New(slog.NewTextHandler(io.Discard, nil))

type fuenteFija struct {
	mu      sync.Mutex
	tickers []string
	falla   error
}

func (f *fuenteFija) leer(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.tickers...), f.falla
}

func (f *fuenteFija) poner(t ...string) {
	f.mu.Lock()
	f.tickers = t
	f.mu.Unlock()
}

func TestManejar(t *testing.T) {
	p := &procesadorFalso{}
	s := NuevoSuscriptor(nil, p, nil, time.Hour, silencio)
	ctx := context.Background()
	s.Manejar(ctx, "ticks.AAPL", `{"version":1,"ticker":"AAPL","precio":"227.48","tamano":"10"}`)
	s.Manejar(ctx, "ticks.AAPL", `no es json`)
	s.Manejar(ctx, "ticks.AAPL", `{"ticker":"MSFT","precio":"1"}`)
	p.falla = errors.New("x")
	s.Manejar(ctx, "ticks.MSFT", `{"precio":"400.1"}`)
	if got := p.lista(); len(got) != 2 || got[0] != "AAPL=227.48" || got[1] != "MSFT=400.1" {
		t.Fatal(got)
	}
}

type suscripcionFalsa struct {
	sub, unsub []string
	falla      error
}

func (f *suscripcionFalsa) Subscribe(_ context.Context, c ...string) error {
	f.sub = append(f.sub, c...)
	return f.falla
}

func (f *suscripcionFalsa) Unsubscribe(_ context.Context, c ...string) error {
	f.unsub = append(f.unsub, c...)
	return f.falla
}

func TestSincronizar(t *testing.T) {
	f := &fuenteFija{tickers: []string{"AAPL", "MSFT"}}
	s := NuevoSuscriptor(nil, &procesadorFalso{}, f.leer, time.Hour, silencio)
	ps := &suscripcionFalsa{}
	ctx := context.Background()
	if err := s.Sincronizar(ctx, ps); err != nil || len(ps.sub) != 2 {
		t.Fatal(ps.sub, err)
	}
	f.poner("MSFT", "TSLA")
	if err := s.Sincronizar(ctx, ps); err != nil {
		t.Fatal(err)
	}
	if ps.sub[2] != "ticks.TSLA" || len(ps.unsub) != 1 || ps.unsub[0] != "ticks.AAPL" {
		t.Fatal(ps.sub, ps.unsub)
	}
	if got := s.Tickers(); len(got) != 2 || got[0] != "MSFT" || got[1] != "TSLA" {
		t.Fatal(got)
	}
	f.falla = errors.New("db01 caído")
	if s.Sincronizar(ctx, ps) == nil {
		t.Fatal("debió fallar la fuente")
	}
	f.falla = nil
	ps.falla = errors.New("db04 caído")
	f.poner("NVDA")
	if s.Sincronizar(ctx, ps) == nil {
		t.Fatal("debió fallar al suscribir")
	}
	f.poner()
	s.actuales = map[string]bool{"NVDA": true}
	if s.Sincronizar(ctx, ps) == nil {
		t.Fatal("debió fallar al cancelar")
	}
	s.sincronizar(ctx, ps) // solo registra el error
}

func TestCorrerConRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	p := &procesadorFalso{}
	f := &fuenteFija{tickers: []string{"AAPL"}}
	s := NuevoSuscriptor(c, p, f.leer, 20*time.Millisecond, silencio)
	ctx, cancelar := context.WithCancel(context.Background())
	termino := make(chan struct{})
	go func() { defer close(termino); s.Correr(ctx) }()

	esperar(t, func() bool { return len(mr.PubSubChannels("ticks.*")) == 1 })
	mr.Publish("ticks.AAPL", `{"ticker":"AAPL","precio":"231"}`)
	esperar(t, func() bool { return len(p.lista()) == 1 })

	f.poner("MSFT")
	s.Avisar()
	s.Avisar() // no bloquea si ya hay un aviso pendiente
	esperar(t, func() bool {
		ch := mr.PubSubChannels("ticks.*")
		return len(ch) == 1 && ch[0] == "ticks.MSFT"
	})
	cancelar()
	<-termino
}

func esperar(t *testing.T, cond func() bool) {
	t.Helper()
	limite := time.Now().Add(3 * time.Second)
	for time.Now().Before(limite) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("la condición no se cumplió a tiempo")
}
