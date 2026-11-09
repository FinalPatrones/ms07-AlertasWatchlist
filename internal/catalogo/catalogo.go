// Package catalogo confirma con ms03 (GET /cotizaciones/{ticker}, red backend)
// que el ticker de una regla existe. Solo un 404 de ms03 rechaza la regla: si
// ms03 no responde, el dominio la acepta para no depender de él.
package catalogo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

// MS03 implementa alertas.Catalogo.
type MS03 struct {
	base    string
	cliente *http.Client
}

// NuevoMS03 crea el adaptador; base es p. ej. http://ms03:8080.
func NuevoMS03(base string, plazo time.Duration) *MS03 {
	return &MS03{base: strings.TrimRight(base, "/"), cliente: &http.Client{Timeout: plazo}}
}

var _ alertas.Catalogo = (*MS03)(nil)

// Existe implementa alertas.Catalogo.
func (m *MS03) Existe(ctx context.Context, ticker string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+"/cotizaciones/"+url.PathEscape(ticker), nil)
	if err != nil {
		return err
	}
	resp, err := m.cliente.Do(req)
	if err != nil {
		return fmt.Errorf("consultar ms03: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		return alertas.ErrTickerNoEncontrado
	default:
		return fmt.Errorf("ms03 respondió %d", resp.StatusCode)
	}
}
