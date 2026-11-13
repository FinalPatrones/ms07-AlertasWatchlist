package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

func TestWatchlist(t *testing.T) {
	pool := base(t)
	repo := NuevaWatchlist(pool)
	ctx := context.Background()
	u := uuid.New()
	t0 := time.Date(2026, 11, 12, 14, 0, 0, 0, time.UTC)

	it, creado, err := repo.Agregar(ctx, u, watchlist.Item{Ticker: "AAPL", AgregadaEn: t0}, 2)
	if err != nil || !creado || it.Ticker != "AAPL" {
		t.Fatal(it, creado, err)
	}
	// Repetida: devuelve la guardada (con su fecha) y no cuenta para el límite.
	otra, creado, err := repo.Agregar(ctx, u, watchlist.Item{Ticker: "AAPL", AgregadaEn: t0.Add(time.Hour)}, 2)
	if err != nil || creado || !otra.AgregadaEn.Equal(t0) {
		t.Fatal(otra, creado, err)
	}
	if _, _, err := repo.Agregar(ctx, u, watchlist.Item{Ticker: "MSFT", AgregadaEn: t0.Add(time.Minute)}, 2); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.Agregar(ctx, u, watchlist.Item{Ticker: "TSLA", AgregadaEn: t0}, 2); !errors.Is(err, watchlist.ErrLimite) {
		t.Fatal(err)
	}
	lista, err := repo.Listar(ctx, u)
	if err != nil || len(lista) != 2 || lista[0].Ticker != "MSFT" {
		t.Fatal(lista, err)
	}
	if existia, err := repo.Quitar(ctx, u, "MSFT"); err != nil || !existia {
		t.Fatal(existia, err)
	}
	if existia, err := repo.Quitar(ctx, u, "MSFT"); err != nil || existia {
		t.Fatal(existia, err)
	}
	if otras, err := repo.Listar(ctx, uuid.New()); err != nil || len(otras) != 0 {
		t.Fatal(otras, err)
	}
}

// Diez altas simultáneas del mismo usuario no pasan el límite.
func TestWatchlistLimiteConcurrente(t *testing.T) {
	pool := base(t)
	repo := NuevaWatchlist(pool)
	ctx := context.Background()
	u := uuid.New()
	tickers := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"}
	var wg sync.WaitGroup
	for _, tk := range tickers {
		wg.Add(1)
		go func(tk string) {
			defer wg.Done()
			_, _, _ = repo.Agregar(ctx, u, watchlist.Item{Ticker: tk, AgregadaEn: time.Now()}, 3)
		}(tk)
	}
	wg.Wait()
	if lista, _ := repo.Listar(ctx, u); len(lista) != 3 {
		t.Fatal(len(lista))
	}
}

func TestWatchlistBaseCerrada(t *testing.T) {
	pool := base(t)
	repo := NuevaWatchlist(pool)
	pool.Close()
	ctx := context.Background()
	if _, err := repo.Listar(ctx, uuid.New()); err == nil {
		t.Fatal("listar")
	}
	if _, _, err := repo.Agregar(ctx, uuid.New(), watchlist.Item{Ticker: "AAPL", AgregadaEn: time.Now()}, 5); err == nil {
		t.Fatal("agregar")
	}
	if _, err := repo.Quitar(ctx, uuid.New(), "AAPL"); err == nil {
		t.Fatal("quitar")
	}
}
