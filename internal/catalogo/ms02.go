package catalogo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

// MS02 confirma con ms02 (GET /acciones/{ticker}, red backend) que una acción
// existe y está habilitada antes de agregarla a la watchlist (AUD-168).
type MS02 struct {
	base    string
	cliente *http.Client
}

// NuevoMS02 crea el adaptador; base es p. ej. http://ms02:8000.
func NuevoMS02(base string, plazo time.Duration) *MS02 {
	return &MS02{base: strings.TrimRight(base, "/"), cliente: &http.Client{Timeout: plazo}}
}

var _ watchlist.Catalogo = (*MS02)(nil)

// accionMS02 es lo que ms07 lee de la respuesta de ms02.
type accionMS02 struct {
	Habilitada *bool `json:"habilitada"`
}

// Habilitada implementa watchlist.Catalogo.
func (m *MS02) Habilitada(ctx context.Context, ticker string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+"/acciones/"+url.PathEscape(ticker), nil)
	if err != nil {
		return err
	}
	resp, err := m.cliente.Do(req)
	if err != nil {
		return fmt.Errorf("consultar ms02: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return watchlist.ErrTickerNoEncontrado
	default:
		return fmt.Errorf("ms02 respondió %d", resp.StatusCode)
	}
	var a accionMS02
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&a); err != nil || a.Habilitada == nil {
		return fmt.Errorf("respuesta de ms02 sin el campo habilitada")
	}
	if !*a.Habilitada {
		return watchlist.ErrTickerNoHabilitado
	}
	return nil
}
