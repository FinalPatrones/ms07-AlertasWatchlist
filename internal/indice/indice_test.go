package indice

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

func regla(ticker string, dir alertas.Direccion, umbral string, estado alertas.Estado) alertas.Regla {
	return alertas.Regla{ID: uuid.New(), Ticker: ticker, Direccion: dir, Umbral: decimal.RequireFromString(umbral), Estado: estado}
}

func probarIndice(t *testing.T, x alertas.Indice) {
	t.Helper()
	ctx := context.Background()
	sobre100 := regla("AAPL", alertas.Sobre, "100", alertas.Activa)
	sobre120 := regla("AAPL", alertas.Sobre, "120.5", alertas.Activa)
	bajo90 := regla("AAPL", alertas.Bajo, "90", alertas.Activa)
	otro := regla("MSFT", alertas.Sobre, "1", alertas.Activa)
	for _, r := range []alertas.Regla{sobre100, sobre120, bajo90, otro} {
		if err := x.Agregar(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	casos := []struct {
		precio string
		quiere []uuid.UUID
	}{
		{"95", nil},
		{"100", []uuid.UUID{sobre100.ID}},
		{"120.5", []uuid.UUID{sobre100.ID, sobre120.ID}},
		{"90", []uuid.UUID{bajo90.ID}},
		{"89.9999", []uuid.UUID{bajo90.ID}},
	}
	for _, c := range casos {
		ids, err := x.Candidatas(ctx, "AAPL", decimal.RequireFromString(c.precio))
		if err != nil || !mismos(ids, c.quiere) {
			t.Errorf("precio %s: %v (%v), se esperaba %v", c.precio, ids, err, c.quiere)
		}
	}
	if err := x.Quitar(ctx, sobre100); err != nil {
		t.Fatal(err)
	}
	// Sin ticker (regla ya borrada en db01): se busca en todo el índice.
	if err := x.Quitar(ctx, alertas.Regla{ID: sobre120.ID}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := x.Candidatas(ctx, "AAPL", decimal.RequireFromString("200")); len(ids) != 0 {
		t.Fatal("quitadas", ids)
	}
	pausada := regla("TSLA", alertas.Sobre, "1", alertas.Pausada)
	if err := x.Reconstruir(ctx, []alertas.Regla{sobre100, pausada}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := x.Candidatas(ctx, "AAPL", decimal.RequireFromString("100")); !mismos(ids, []uuid.UUID{sobre100.ID}) {
		t.Fatal("reconstruido", ids)
	}
	for _, tk := range []string{"MSFT", "TSLA"} {
		if ids, _ := x.Candidatas(ctx, tk, decimal.RequireFromString("1000")); len(ids) != 0 {
			t.Fatal(tk, "no debía quedar", ids)
		}
	}
}

func mismos(a, b []uuid.UUID) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[uuid.UUID]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, x := range b {
		if !set[x] {
			return false
		}
	}
	return true
}

func TestMemoria(t *testing.T) { probarIndice(t, NuevaMemoria()) }

func TestRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	probarIndice(t, NuevoRedis(c))
	if !mr.Exists(Llave("AAPL", alertas.Sobre)) {
		t.Fatal("debía quedar alertas:AAPL:sobre")
	}
	// Un miembro que no es UUID se ignora.
	if _, err := mr.ZAdd(Llave("AAPL", alertas.Sobre), 1, "basura"); err != nil {
		t.Fatal(err)
	}
	ids, err := NuevoRedis(c).Candidatas(context.Background(), "AAPL", decimal.RequireFromString("100"))
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
}

func TestRedisCaido(t *testing.T) {
	mr := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	x := NuevoRedis(c)
	mr.Close()
	ctx := context.Background()
	if x.Agregar(ctx, regla("A", alertas.Sobre, "1", alertas.Activa)) == nil {
		t.Fatal("agregar")
	}
	if x.Quitar(ctx, alertas.Regla{ID: uuid.New()}) == nil {
		t.Fatal("quitar")
	}
	if _, err := x.Candidatas(ctx, "A", decimal.NewFromInt(1)); err == nil {
		t.Fatal("candidatas")
	}
	if x.Reconstruir(ctx, nil) == nil {
		t.Fatal("reconstruir")
	}
}
