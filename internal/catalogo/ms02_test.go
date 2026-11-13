package catalogo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

func TestHabilitada(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/acciones/AAPL":
			_, _ = w.Write([]byte(`{"ticker":"AAPL","habilitada":true}`))
		case "/acciones/GME":
			_, _ = w.Write([]byte(`{"ticker":"GME","habilitada":false}`))
		case "/acciones/RARO":
			_, _ = w.Write([]byte(`{"ticker":"RARO"}`))
		case "/acciones/ZZZZ":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	m := NuevoMS02(srv.URL+"/", time.Second)
	ctx := context.Background()
	if err := m.Habilitada(ctx, "AAPL"); err != nil {
		t.Fatal(err)
	}
	if err := m.Habilitada(ctx, "GME"); !errors.Is(err, watchlist.ErrTickerNoHabilitado) {
		t.Fatal(err)
	}
	if err := m.Habilitada(ctx, "ZZZZ"); !errors.Is(err, watchlist.ErrTickerNoEncontrado) {
		t.Fatal(err)
	}
	if err := m.Habilitada(ctx, "RARO"); err == nil {
		t.Fatal("sin el campo habilitada no se puede confirmar")
	}
	if err := m.Habilitada(ctx, "MSFT"); err == nil || errors.Is(err, watchlist.ErrTickerNoEncontrado) {
		t.Fatal("un 503 es una falla de ms02, no un ticker desconocido", err)
	}
	if err := NuevoMS02("http://127.0.0.1:1", 200*time.Millisecond).Habilitada(ctx, "AAPL"); err == nil {
		t.Fatal("ms02 caído")
	}
	if err := NuevoMS02("http://[::1", time.Second).Habilitada(ctx, "AAPL"); err == nil {
		t.Fatal("URL inválida")
	}
}
