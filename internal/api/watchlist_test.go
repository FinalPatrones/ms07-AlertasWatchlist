package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/acceso"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/pruebas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

type bancoWatchlist struct {
	r    *gin.Engine
	repo *pruebas.Watchlist
}

func nuevoBancoWatchlist(politica acceso.Politica, cat watchlist.Catalogo, tope int) *bancoWatchlist {
	gin.SetMode(gin.TestMode)
	repo := pruebas.NuevaWatchlist()
	r := gin.New()
	RegistrarWatchlist(r, watchlist.NuevoServicio(repo, cat, tope), politica, silencio)
	return &bancoWatchlist{r: r, repo: repo}
}

func (b *bancoWatchlist) pedir(metodo, ruta, usuario string, cabeceras ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(metodo, ruta, nil)
	if usuario != "" {
		req.Header.Set(acceso.CabeceraID, usuario)
	}
	for i := 0; i+1 < len(cabeceras); i += 2 {
		req.Header.Set(cabeceras[i], cabeceras[i+1])
	}
	w := httptest.NewRecorder()
	b.r.ServeHTTP(w, req)
	return w
}

func TestWatchlistPremiumAgregaYQuita(t *testing.T) {
	b := nuevoBancoWatchlist(acceso.SoloPremium{}, pruebas.CatalogoMS02{}, 2)
	u := uuid.NewString()
	premium := []string{acceso.CabeceraPremium, "true"}

	w := b.pedir(http.MethodPost, "/watchlist/aapl", u, premium...)
	if w.Code != http.StatusCreated || w.Header().Get("Location") != "/watchlist/AAPL" {
		t.Fatal(w.Code, w.Body)
	}
	if w := b.pedir(http.MethodPost, "/watchlist/AAPL", u, premium...); w.Code != http.StatusOK {
		t.Fatal("repetida", w.Code, w.Body)
	}
	if w := b.pedir(http.MethodPost, "/watchlist/MSFT", u, premium...); w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body)
	}
	if w := b.pedir(http.MethodPost, "/watchlist/TSLA", u, premium...); w.Code != http.StatusConflict || codigoError(t, w) != "limite_watchlist" {
		t.Fatal(w.Code, w.Body)
	}

	w = b.pedir(http.MethodGet, "/watchlist", u, premium...)
	var lista WatchlistJSON
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &lista) != nil || len(lista.Acciones) != 2 || lista.Maximo != 2 {
		t.Fatal(w.Code, w.Body)
	}

	if w := b.pedir(http.MethodDelete, "/watchlist/AAPL", u, premium...); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	if w := b.pedir(http.MethodDelete, "/watchlist/AAPL", u, premium...); w.Code != http.StatusNoContent {
		t.Fatal("DELETE idempotente", w.Code)
	}
	w = b.pedir(http.MethodGet, "/watchlist", u, premium...)
	_ = json.Unmarshal(w.Body.Bytes(), &lista)
	if len(lista.Acciones) != 1 || lista.Acciones[0].Ticker != "MSFT" {
		t.Fatal(lista)
	}
}

func TestWatchlistNoPremiumRecibe403(t *testing.T) {
	b := nuevoBancoWatchlist(acceso.SoloPremium{}, pruebas.CatalogoMS02{}, 0)
	u := uuid.NewString()
	casos := []struct{ metodo, ruta string }{
		{http.MethodGet, "/watchlist"}, {http.MethodPost, "/watchlist/AAPL"}, {http.MethodDelete, "/watchlist/AAPL"},
	}
	for _, c := range casos {
		for _, cab := range [][]string{{acceso.CabeceraPremium, "false"}, nil} {
			w := b.pedir(c.metodo, c.ruta, u, cab...)
			if w.Code != http.StatusForbidden || codigoError(t, w) != "premium_requerido" {
				t.Errorf("%s %s %v: %d %s", c.metodo, c.ruta, cab, w.Code, w.Body)
			}
		}
	}
	if w := b.pedir(http.MethodGet, "/watchlist", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("sin identidad", w.Code)
	}
	// Con la política abierta (hoy, sin ms11) cualquier usuario autenticado entra.
	abierta := nuevoBancoWatchlist(acceso.Abierta{}, pruebas.CatalogoMS02{}, 0)
	if w := abierta.pedir(http.MethodPost, "/watchlist/AAPL", u); w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body)
	}
}

func TestWatchlistErrores(t *testing.T) {
	cat := pruebas.CatalogoMS02{Desconocidos: map[string]bool{"ZZZZ": true}, Deshabilitados: map[string]bool{"GME": true}}
	b := nuevoBancoWatchlist(acceso.Abierta{}, cat, 0)
	u := uuid.NewString()
	casos := []struct {
		metodo, ruta string
		estado       int
		codigo       string
	}{
		{http.MethodPost, "/watchlist/1BAD", http.StatusBadRequest, "datos_invalidos"},
		{http.MethodDelete, "/watchlist/1BAD", http.StatusBadRequest, "datos_invalidos"},
		{http.MethodPost, "/watchlist/ZZZZ", http.StatusUnprocessableEntity, "ticker_no_encontrado"},
		{http.MethodPost, "/watchlist/GME", http.StatusUnprocessableEntity, "ticker_no_habilitado"},
	}
	for _, c := range casos {
		w := b.pedir(c.metodo, c.ruta, u)
		if w.Code != c.estado || codigoError(t, w) != c.codigo {
			t.Errorf("%s %s: %d %s", c.metodo, c.ruta, w.Code, w.Body)
		}
	}
	caido := nuevoBancoWatchlist(acceso.Abierta{}, pruebas.CatalogoMS02{Falla: pruebas.ErrFalla}, 0)
	if w := caido.pedir(http.MethodPost, "/watchlist/AAPL", u); w.Code != http.StatusServiceUnavailable || codigoError(t, w) != "catalogo_no_disponible" {
		t.Fatal(w.Code, w.Body)
	}
	b.repo.Falla = pruebas.ErrFalla
	for _, c := range []struct{ metodo, ruta string }{
		{http.MethodGet, "/watchlist"}, {http.MethodPost, "/watchlist/AAPL"}, {http.MethodDelete, "/watchlist/AAPL"},
	} {
		if w := b.pedir(c.metodo, c.ruta, u); w.Code != http.StatusInternalServerError || codigoError(t, w) != "error_interno" {
			t.Errorf("%s %s: %d", c.metodo, c.ruta, w.Code)
		}
	}
}

// politicaQueNiega devuelve un error distinto de premium.
type politicaQueNiega struct{}

func (politicaQueNiega) Permitir(acceso.Identidad) error { return acceso.ErrSinPermiso }
func (politicaQueNiega) Nombre() string                  { return "niega" }

func TestWatchlistSinPermiso(t *testing.T) {
	b := nuevoBancoWatchlist(politicaQueNiega{}, nil, 0)
	if w := b.pedir(http.MethodGet, "/watchlist", uuid.NewString()); w.Code != http.StatusForbidden || codigoError(t, w) != "sin_permiso" {
		t.Fatal(w.Code, w.Body)
	}
}
