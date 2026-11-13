package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/acceso"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/indice"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/pruebas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

var silencio = slog.New(slog.NewTextHandler(io.Discard, nil))

type banco struct {
	r       *gin.Engine
	repo    *pruebas.Repositorio
	s       *alertas.Servicio
	usuario string
}

func nuevoBanco(t *testing.T, politica acceso.Politica) *banco {
	t.Helper()
	gin.SetMode(gin.TestMode)
	repo := pruebas.NuevoRepositorio()
	cfg := alertas.ConfigPorDefecto()
	cfg.MaxActivasPorUsuario = 2
	s := alertas.NuevoServicio(repo, indice.NuevaMemoria(), pruebas.Catalogo{Desconocidos: map[string]bool{"ZZZZ": true}}, cfg)
	r := gin.New()
	Registrar(r, s, politica, silencio)
	RegistrarWatchlist(r, watchlist.NuevoServicio(pruebas.NuevaWatchlist(), pruebas.CatalogoMS02{}, 0), politica, silencio)
	if err := RegistrarDocs(r); err != nil {
		t.Fatal(err)
	}
	return &banco{r: r, repo: repo, s: s, usuario: uuid.NewString()}
}

func (b *banco) pedir(metodo, ruta, cuerpo string, cabeceras ...string) *httptest.ResponseRecorder {
	var rd io.Reader
	if cuerpo != "" {
		rd = strings.NewReader(cuerpo)
	}
	req := httptest.NewRequest(metodo, ruta, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(acceso.CabeceraID, b.usuario)
	for i := 0; i+1 < len(cabeceras); i += 2 {
		req.Header.Set(cabeceras[i], cabeceras[i+1])
	}
	w := httptest.NewRecorder()
	b.r.ServeHTTP(w, req)
	return w
}

func codigoError(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var e ErrorJSON
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return e.Error
}

func TestFlujoCompleto(t *testing.T) {
	b := nuevoBanco(t, acceso.Abierta{})
	w := b.pedir(http.MethodPost, "/alertas", `{"ticker":"aapl","direccion":"SOBRE","umbral":"230.50","recurrente":false}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var r ReglaJSON
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	if r.Ticker != "AAPL" || r.Umbral != "230.5" || r.Estado != "ACTIVA" || w.Header().Get("Location") != "/alertas/"+r.ID {
		t.Fatalf("%+v", r)
	}
	// Umbral como número JSON.
	if w := b.pedir(http.MethodPost, "/alertas", `{"ticker":"MSFT","direccion":"BAJO","umbral":400}`); w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body)
	}
	if w := b.pedir(http.MethodPost, "/alertas", `{"ticker":"TSLA","direccion":"BAJO","umbral":1}`); codigoError(t, w) != "limite_reglas" || w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}

	w = b.pedir(http.MethodGet, "/alertas", "")
	var lista ListaJSON
	_ = json.Unmarshal(w.Body.Bytes(), &lista)
	if w.Code != 200 || len(lista.Reglas) != 2 || lista.MaximoActivas != 2 || lista.Enfriamiento != 900 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	w = b.pedir(http.MethodPatch, "/alertas/"+r.ID, `{"estado":"PAUSADA","umbral":225,"direccion":"BAJO","recurrente":true}`)
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	if w.Code != 200 || r.Estado != "PAUSADA" || r.Umbral != "225" || r.Direccion != "BAJO" || !r.Recurrente {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := b.pedir(http.MethodPatch, "/alertas/"+r.ID, `{"estado":"ACTIVA"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}

	// Disparo y su historial.
	if n, _ := b.s.ProcesarTick(t.Context(), "AAPL", decimal.RequireFromString("224")); n != 1 {
		t.Fatal("debió dispararse", n)
	}
	w = b.pedir(http.MethodGet, "/alertas/"+r.ID+"/historial", "")
	var h HistorialJSON
	_ = json.Unmarshal(w.Body.Bytes(), &h)
	if w.Code != 200 || len(h.Disparos) != 1 || h.Disparos[0].Precio != "224" || h.ReglaID != r.ID {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	if w := b.pedir(http.MethodDelete, "/alertas/"+r.ID, ""); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	if w := b.pedir(http.MethodDelete, "/alertas/"+r.ID, ""); codigoError(t, w) != "regla_no_encontrada" {
		t.Fatal(w.Code)
	}
}

func TestErrores(t *testing.T) {
	b := nuevoBanco(t, acceso.Abierta{})
	casos := []struct {
		metodo, ruta, cuerpo string
		estado               int
		codigo               string
	}{
		{http.MethodPost, "/alertas", `no json`, 400, "datos_invalidos"},
		{http.MethodPost, "/alertas", `{"ticker":"AAPL","direccion":"SOBRE","umbral":"abc"}`, 400, "datos_invalidos"},
		{http.MethodPost, "/alertas", `{"ticker":"AAPL","direccion":"ARRIBA","umbral":"1"}`, 400, "datos_invalidos"},
		{http.MethodPost, "/alertas", `{"ticker":"AAPL","direccion":"SOBRE","umbral":"0"}`, 400, "datos_invalidos"},
		{http.MethodPost, "/alertas", `{"ticker":"ZZZZ","direccion":"SOBRE","umbral":"1"}`, 422, "ticker_no_encontrado"},
		{http.MethodPatch, "/alertas/no-es-uuid", `{}`, 404, "regla_no_encontrada"},
		{http.MethodPatch, "/alertas/" + uuid.NewString(), `{"estado":"PAUSADA"}`, 404, "regla_no_encontrada"},
		{http.MethodPatch, "/alertas/" + uuid.NewString(), `[`, 400, "datos_invalidos"},
		{http.MethodGet, "/alertas/" + uuid.NewString() + "/historial", "", 404, "regla_no_encontrada"},
		{http.MethodGet, "/alertas/x/historial", "", 404, "regla_no_encontrada"},
		{http.MethodDelete, "/alertas/x", "", 404, "regla_no_encontrada"},
	}
	for _, c := range casos {
		w := b.pedir(c.metodo, c.ruta, c.cuerpo)
		if w.Code != c.estado || codigoError(t, w) != c.codigo {
			t.Errorf("%s %s %s: %d %s", c.metodo, c.ruta, c.cuerpo, w.Code, w.Body)
		}
	}
	// PATCH sin campos.
	w := b.pedir(http.MethodPost, "/alertas", `{"ticker":"AAPL","direccion":"SOBRE","umbral":"1"}`)
	var r ReglaJSON
	_ = json.Unmarshal(w.Body.Bytes(), &r)
	if w := b.pedir(http.MethodPatch, "/alertas/"+r.ID, `{}`); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
	// Falla de db01: 500 sin detalles.
	b.repo.Falla = pruebas.ErrFalla
	for _, ruta := range []string{"/alertas", "/alertas/" + r.ID + "/historial"} {
		if w := b.pedir(http.MethodGet, ruta, ""); w.Code != 500 || codigoError(t, w) != "error_interno" {
			t.Fatal(ruta, w.Code, w.Body)
		}
	}
	if w := b.pedir(http.MethodPost, "/admin/alertas/reindexar", "", acceso.CabeceraRoles, "ADMINISTRADOR"); w.Code != 500 {
		t.Fatal(w.Code)
	}
}

func TestIdentidadYPolitica(t *testing.T) {
	b := nuevoBanco(t, acceso.SoloPremium{})
	b.usuario = "no-es-uuid"
	if w := b.pedir(http.MethodGet, "/alertas", ""); w.Code != 401 || codigoError(t, w) != "sin_identidad" {
		t.Fatal(w.Code, w.Body)
	}
	b.usuario = uuid.NewString()
	if w := b.pedir(http.MethodGet, "/alertas", ""); w.Code != 403 || codigoError(t, w) != "premium_requerido" {
		t.Fatal("sin la cabecera premium no entra", w.Code, w.Body)
	}
	if w := b.pedir(http.MethodGet, "/alertas", "", acceso.CabeceraPremium, "false"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := b.pedir(http.MethodGet, "/alertas", "", acceso.CabeceraPremium, "true"); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	nuevoBancoNegado := nuevoBanco(t, politicaNegada{})
	if w := nuevoBancoNegado.pedir(http.MethodGet, "/alertas", ""); w.Code != 403 || codigoError(t, w) != "sin_permiso" {
		t.Fatal(w.Code, w.Body)
	}
}

type politicaNegada struct{}

func (politicaNegada) Permitir(acceso.Identidad) error { return acceso.ErrSinPermiso }
func (politicaNegada) Nombre() string                  { return "negada" }

func TestReindexarSoloAdministrador(t *testing.T) {
	b := nuevoBanco(t, acceso.Abierta{})
	b.pedir(http.MethodPost, "/alertas", `{"ticker":"AAPL","direccion":"SOBRE","umbral":"1"}`)
	if w := b.pedir(http.MethodPost, "/admin/alertas/reindexar", "", acceso.CabeceraRoles, "INVERSIONISTA"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := b.pedir(http.MethodPost, "/admin/alertas/reindexar", "", acceso.CabeceraRoles, "INVERSIONISTA,ADMINISTRADOR")
	var res ReindexarJSON
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.Reglas != 1 || res.Tickers != 1 {
		t.Fatal(w.Code, w.Body)
	}
}

type especificacion struct {
	OpenAPI string                                `json:"openapi"`
	Servers []struct{ URL string }                `json:"servers"`
	Paths   map[string]map[string]json.RawMessage `json:"paths"`
}

func TestEspecificacion(t *testing.T) {
	b := nuevoBanco(t, acceso.Abierta{})
	w := b.pedir(http.MethodGet, "/docs/openapi.json", "")
	var e especificacion
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &e) != nil || !strings.HasPrefix(e.OpenAPI, "3.") {
		t.Fatal(w.Code, w.Body.String()[:min(200, w.Body.Len())])
	}
	if len(e.Servers) != 2 || e.Servers[0].URL != "/api" {
		t.Fatal(e.Servers)
	}
	cuerpo := w.Body.String()
	for _, debe := range []string{"premium_requerido", `"230.50"`, `"ultimoDisparoEn"`, `"409"`, `"422"`, `"jwt":[]`} {
		if !strings.Contains(cuerpo, debe) {
			t.Errorf("la especificación no contiene %s", debe)
		}
	}
	// Cada ruta de Registrar está documentada, y nada más.
	parametro := regexp.MustCompile(`:([a-z]+)`)
	rutas := 0
	for _, ruta := range b.r.Routes() {
		if strings.HasPrefix(ruta.Path, "/docs") {
			continue
		}
		rutas++
		p := parametro.ReplaceAllString(ruta.Path, "{$1}")
		if _, ok := e.Paths[p][strings.ToLower(ruta.Method)]; !ok {
			t.Errorf("%s %s sin documentar", ruta.Method, p)
		}
	}
	if len(operaciones) != rutas {
		t.Errorf("%d operaciones documentadas para %d rutas", len(operaciones), rutas)
	}
	ui := b.pedir(http.MethodGet, "/docs/", "", "X-Forwarded-Prefix", "/ms07")
	if ui.Code != 200 || !strings.Contains(ui.Body.String(), "/ms07/docs/openapi.json") {
		t.Fatal(ui.Code)
	}
	if mal := b.pedir(http.MethodGet, "/docs/", "", "X-Forwarded-Prefix", "/<x>"); strings.Contains(mal.Body.String(), "<x>") {
		t.Fatal("prefijo inválido")
	}
}
