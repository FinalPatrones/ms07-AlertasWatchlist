package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/eventos"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/indice"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/pruebas"
)

var silencio = slog.New(slog.NewTextHandler(io.Discard, nil))

func entorno(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigDesdeEntorno(t *testing.T) {
	if _, err := ConfigDesdeEntorno(entorno(nil)); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatal("DATABASE_URL es obligatoria", err)
	}
	cfg, err := ConfigDesdeEntorno(entorno(map[string]string{"DATABASE_URL": "postgresql://x"}))
	if err != nil || cfg.Puerto != "8080" || cfg.SoloPremium || cfg.MS03URL != MS03PorDefecto ||
		cfg.Alertas.MaxActivasPorUsuario != 50 || cfg.Alertas.Enfriamiento != 15*time.Minute ||
		cfg.MS02URL != MS02PorDefecto || cfg.WatchlistMax != 0 {
		t.Fatalf("%+v %v", cfg, err)
	}
	cfg, err = ConfigDesdeEntorno(entorno(map[string]string{
		"DATABASE_URL": "postgresql://x", "ALERTAS_SOLO_PREMIUM": "true", "ALERTAS_MAX_ACTIVAS": "10",
		"ALERTAS_ENFRIAMIENTO": "5m", "OUTBOX_INTERVALO": "2s", "MS03_URL": "no", "MS02_URL": "no", "WATCHLIST_MAX": "20",
		"REDIS_STATE_URL": "redis://:c@db05:6379/0", "REDIS_CACHE_URL": "redis://:c@db04:6379/0",
	}))
	if err != nil || !cfg.SoloPremium || cfg.Alertas.MaxActivasPorUsuario != 10 || cfg.Alertas.Enfriamiento != 5*time.Minute ||
		cfg.IntervaloOutbox != 2*time.Second || cfg.MS03URL != "" || cfg.MS02URL != "" || cfg.WatchlistMax != 20 {
		t.Fatalf("%+v %v", cfg, err)
	}
	malos := []map[string]string{
		{"ALERTAS_SOLO_PREMIUM": "quizas"},
		{"ALERTAS_MAX_ACTIVAS": "0"},
		{"ALERTAS_ENFRIAMIENTO": "ayer"},
		{"REDIS_STATE_URL": "http://x"},
		{"WATCHLIST_MAX": "0"},
		{"WATCHLIST_MAX": "mil"},
	}
	for _, m := range malos {
		m["DATABASE_URL"] = "postgresql://x"
		if _, err := ConfigDesdeEntorno(entorno(m)); err == nil {
			t.Errorf("%v debió fallar", m)
		}
	}
}

// Armar contra PostgreSQL real (MS07_PG_PRUEBAS) y Redis en memoria (miniredis):
// crea una regla por HTTP, publica un tick en db04 y espera el evento en el outbox.
func TestArmarYCorrer(t *testing.T) {
	url := os.Getenv("MS07_PG_PRUEBAS")
	if url == "" {
		t.Skip("sin MS07_PG_PRUEBAS")
	}
	mr := miniredis.RunT(t)
	// ms02 de mentira: toda acción está habilitada.
	ms02 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"habilitada":true}`))
	}))
	defer ms02.Close()
	cfg, err := ConfigDesdeEntorno(entorno(map[string]string{
		"MS02_URL":     ms02.URL,
		"DATABASE_URL": url, "REDIS_STATE_URL": "redis://" + mr.Addr() + "/0", "REDIS_CACHE_URL": "redis://" + mr.Addr() + "/1",
		"MS03_URL": "no", "TICKS_RESINCRONIZAR": "50ms", "RABBITMQ_URL_SOPORTE": os.Getenv("RABBIT_URL_PRUEBAS"),
		"OUTBOX_INTERVALO": "50ms",
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancelar := context.WithCancel(context.Background())
	defer cancelar()
	a, err := Armar(ctx, cfg, silencio)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Cerrar()
	if _, err := a.pool.Exec(ctx, "DELETE FROM regla_alerta; DELETE FROM outbox; DELETE FROM watchlist_accion"); err != nil {
		t.Fatal(err)
	}
	termino := make(chan struct{})
	go func() { defer close(termino); a.Correr(ctx) }()

	usuario := uuid.NewString()
	req := httptest.NewRequest(http.MethodPost, "/alertas", strings.NewReader(`{"ticker":"AAPL","direccion":"SOBRE","umbral":"100"}`))
	req.Header.Set("X-Usuario-Id", usuario)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.Router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body)
	}
	// La watchlist queda montada y valida contra ms02.
	req = httptest.NewRequest(http.MethodPost, "/watchlist/aapl", nil)
	req.Header.Set("X-Usuario-Id", usuario)
	w = httptest.NewRecorder()
	a.Router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatal("watchlist", w.Code, w.Body)
	}
	esperar(t, func() bool { return len(mr.PubSubChannels("ticks.*")) == 1 })
	mr.Publish("ticks.AAPL", `{"ticker":"AAPL","precio":"101"}`)
	esperar(t, func() bool {
		var n int
		_ = a.pool.QueryRow(ctx, "SELECT count(*) FROM disparo_alerta").Scan(&n)
		return n == 1
	})

	w = httptest.NewRecorder()
	a.Router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/salud", nil))
	var s SaludJSON
	_ = json.Unmarshal(w.Body.Bytes(), &s)
	if w.Code != 200 || s.Dependencias["db01"] != "ok" || s.Dependencias["db05"] != "ok" || s.Politica != "abierta" {
		t.Fatal(w.Code, w.Body)
	}
	cancelar()
	<-termino
}

func TestSaludDegradada(t *testing.T) {
	a := &App{log: silencio}
	h := a.salud([]chequeo{
		{"db01", func(context.Context) error { return context.DeadlineExceeded }, true},
		{"db04", nil, false},
		{"db05", func(context.Context) error { return nil }, false},
	}, time.Second, "abierta")
	w := httptest.NewRecorder()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/salud", nil)
	h(c)
	var s SaludJSON
	_ = json.Unmarshal(w.Body.Bytes(), &s)
	if w.Code != 503 || s.Estado != "degradado" || s.Dependencias["db04"] != "sin_configurar" || s.Dependencias["db05"] != "ok" {
		t.Fatal(w.Code, w.Body)
	}
	if pingRedis(nil) != nil {
		t.Fatal("sin cliente no hay chequeo")
	}
}

func TestArmarSinBase(t *testing.T) {
	cfg := Config{DatabaseURL: "postgresql://nadie:x@127.0.0.1:1/x?connect_timeout=1"}
	if _, err := Armar(context.Background(), cfg, silencio); err == nil {
		t.Fatal("sin db01 no arranca")
	}
}

func esperar(t *testing.T, cond func() bool) {
	t.Helper()
	limite := time.Now().Add(5 * time.Second)
	for time.Now().Before(limite) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("la condición no se cumplió a tiempo")
}

func TestManejadorSuscripciones(t *testing.T) {
	repo := pruebas.NuevoRepositorio()
	s := alertas.NuevoServicio(repo, indice.NuevaMemoria(), nil, alertas.ConfigPorDefecto())
	manejar := ManejadorSuscripciones(s)
	ctx := context.Background()
	if err := manejar(ctx, []byte(`{"tipo":"PagoFallido"}`)); err != nil {
		t.Fatal("un tipo ajeno se confirma", err)
	}
	if err := manejar(ctx, []byte(`no es json`)); !errors.Is(err, eventos.ErrInvalido) {
		t.Fatal("cuerpo inválido va a la DLQ", err)
	}
	valido := fmt.Appendf(nil, `{"eventId":%q,"tipo":"SuscripcionActivada","ocurridoEn":"2026-11-24T12:00:00Z","usuarioId":%q}`,
		uuid.NewString(), uuid.NewString())
	if err := manejar(ctx, valido); err == nil || errors.Is(err, eventos.ErrInvalido) {
		t.Fatal("sin repositorio de suscripciones se reintenta", err)
	}
}
