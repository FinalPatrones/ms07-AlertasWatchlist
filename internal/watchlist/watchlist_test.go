package watchlist_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/pruebas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

func TestAgregarListarYQuitar(t *testing.T) {
	ctx := context.Background()
	hora := time.Date(2026, 11, 12, 14, 0, 0, 0, time.UTC)
	s := watchlist.NuevoServicio(pruebas.NuevaWatchlist(), pruebas.CatalogoMS02{}, 2).
		ConReloj(func() time.Time { hora = hora.Add(time.Minute); return hora })
	u := uuid.New()

	it, creado, err := s.Agregar(ctx, u, " aapl ")
	if err != nil || !creado || it.Ticker != "AAPL" {
		t.Fatal(it, creado, err)
	}
	// Agregar otra vez no es un error ni cambia la fecha.
	otra, creado, err := s.Agregar(ctx, u, "AAPL")
	if err != nil || creado || !otra.AgregadaEn.Equal(it.AgregadaEn) {
		t.Fatal(otra, creado, err)
	}
	if _, _, err := s.Agregar(ctx, u, "MSFT"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Agregar(ctx, u, "TSLA"); !errors.Is(err, watchlist.ErrLimite) {
		t.Fatal("límite", err)
	}
	lista, err := s.Listar(ctx, u)
	if err != nil || len(lista) != 2 || lista[0].Ticker != "MSFT" || lista[1].Ticker != "AAPL" {
		t.Fatal("la más reciente primero", lista, err)
	}
	// Las listas son por usuario.
	if otras, _ := s.Listar(ctx, uuid.New()); len(otras) != 0 {
		t.Fatal(otras)
	}
	if existia, err := s.Quitar(ctx, u, "msft"); err != nil || !existia {
		t.Fatal(existia, err)
	}
	if existia, err := s.Quitar(ctx, u, "MSFT"); err != nil || existia {
		t.Fatal("quitar dos veces", existia, err)
	}
	if s.Maximo() != 2 {
		t.Fatal(s.Maximo())
	}
}

func TestValidaContraMS02(t *testing.T) {
	ctx := context.Background()
	u := uuid.New()
	cat := pruebas.CatalogoMS02{Desconocidos: map[string]bool{"ZZZZ": true}, Deshabilitados: map[string]bool{"GME": true}}
	s := watchlist.NuevoServicio(pruebas.NuevaWatchlist(), cat, 0)
	if s.Maximo() != watchlist.MaxPorUsuarioPorDefecto {
		t.Fatal(s.Maximo())
	}
	if _, _, err := s.Agregar(ctx, u, "ZZZZ"); !errors.Is(err, watchlist.ErrTickerNoEncontrado) {
		t.Fatal(err)
	}
	if _, _, err := s.Agregar(ctx, u, "GME"); !errors.Is(err, watchlist.ErrTickerNoHabilitado) {
		t.Fatal(err)
	}
	if _, _, err := s.Agregar(ctx, u, "1BAD"); !errors.Is(err, alertas.ErrDatosInvalidos) {
		t.Fatal("formato", err)
	}
	if _, err := s.Quitar(ctx, u, ""); !errors.Is(err, alertas.ErrDatosInvalidos) {
		t.Fatal("formato al quitar", err)
	}
	// ms02 caído: no se agrega sin confirmar (regla de AUD-168).
	caido := watchlist.NuevoServicio(pruebas.NuevaWatchlist(), pruebas.CatalogoMS02{Falla: pruebas.ErrFalla}, 0)
	if _, _, err := caido.Agregar(ctx, u, "AAPL"); !errors.Is(err, watchlist.ErrCatalogoNoDisponible) {
		t.Fatal(err)
	}
	// Sin catálogo (MS02_URL=no) se acepta cualquier ticker con formato válido.
	sinCatalogo := watchlist.NuevoServicio(pruebas.NuevaWatchlist(), nil, 0)
	if _, creado, err := sinCatalogo.Agregar(ctx, u, "ZZZZ"); err != nil || !creado {
		t.Fatal(creado, err)
	}
}
