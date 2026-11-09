package catalogo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

func TestExiste(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cotizaciones/AAPL":
			w.WriteHeader(http.StatusOK)
		case "/cotizaciones/ZZZZ":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	m := NuevoMS03(srv.URL+"/", time.Second)
	ctx := context.Background()
	if err := m.Existe(ctx, "AAPL"); err != nil {
		t.Fatal(err)
	}
	if err := m.Existe(ctx, "ZZZZ"); !errors.Is(err, alertas.ErrTickerNoEncontrado) {
		t.Fatal(err)
	}
	if err := m.Existe(ctx, "MSFT"); err == nil || errors.Is(err, alertas.ErrTickerNoEncontrado) {
		t.Fatal("un 503 no rechaza el ticker", err)
	}
	if err := NuevoMS03("http://127.0.0.1:1", 200*time.Millisecond).Existe(ctx, "AAPL"); err == nil {
		t.Fatal("ms03 caído")
	}
	if err := NuevoMS03("http://[::1", time.Second).Existe(ctx, "AAPL"); err == nil {
		t.Fatal("URL inválida")
	}
}
