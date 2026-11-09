package alertas_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/indice"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/pruebas"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func TestNormalizarTicker(t *testing.T) {
	for _, ok := range []string{"aapl", " BRK.B ", "FAKEPACA", "A"} {
		if _, err := alertas.NormalizarTicker(ok); err != nil {
			t.Errorf("%q debió ser válido: %v", ok, err)
		}
	}
	for _, malo := range []string{"", "1ABC", "AB-C", "ABCDEFGHIJK", "AÑO"} {
		_, err := alertas.NormalizarTicker(malo)
		if !errors.Is(err, alertas.ErrDatosInvalidos) {
			t.Errorf("%q debió ser inválido, llegó %v", malo, err)
		}
	}
}

func TestValidaciones(t *testing.T) {
	if dir, err := alertas.ValidarDireccion("sobre"); err != nil || dir != alertas.Sobre {
		t.Fatal(dir, err)
	}
	if _, err := alertas.ValidarDireccion("ARRIBA"); err == nil {
		t.Fatal("ARRIBA no es una dirección")
	}
	for _, malo := range []string{"0", "-1", "1000000000.0001", "1.23456"} {
		if err := alertas.ValidarUmbral(d(malo)); err == nil {
			t.Errorf("umbral %s debió fallar", malo)
		}
	}
	if err := alertas.ValidarUmbral(d("1000000000")); err != nil {
		t.Fatal(err)
	}
	if e, err := alertas.ValidarEstadoPedido("pausada"); err != nil || e != alertas.Pausada {
		t.Fatal(e, err)
	}
	if _, err := alertas.ValidarEstadoPedido("DISPARADA"); err == nil {
		t.Fatal("un usuario no puede pedir DISPARADA")
	}
	var v *alertas.ErrorValidacion
	err := alertas.ValidarUmbral(d("0"))
	if !errors.As(err, &v) || v.Error() == "" {
		t.Fatal("se esperaba ErrorValidacion con mensaje")
	}
}

func TestCumple(t *testing.T) {
	sobre := alertas.Regla{Direccion: alertas.Sobre, Umbral: d("100")}
	bajo := alertas.Regla{Direccion: alertas.Bajo, Umbral: d("100")}
	casos := []struct {
		r      alertas.Regla
		precio string
		quiere bool
	}{
		{sobre, "100", true}, {sobre, "100.0001", true}, {sobre, "99.9999", false},
		{bajo, "100", true}, {bajo, "99", true}, {bajo, "100.01", false},
	}
	for _, c := range casos {
		if got := c.r.Cumple(d(c.precio)); got != c.quiere {
			t.Errorf("%s %s con %s: %v", c.r.Direccion, c.r.Umbral, c.precio, got)
		}
	}
}

func TestAplicar(t *testing.T) {
	r := alertas.Regla{Direccion: alertas.Sobre, Umbral: d("10"), Estado: alertas.Disparada}
	bajo, umbral, rec, activa := alertas.Bajo, d("12.5"), true, alertas.Activa
	c := alertas.CambiosRegla{Direccion: &bajo, Umbral: &umbral, Recurrente: &rec, Estado: &activa}
	if c.Vacio() {
		t.Fatal("no está vacío")
	}
	out, err := r.Aplicar(c)
	if err != nil || out.Direccion != alertas.Bajo || !out.Umbral.Equal(umbral) || !out.Recurrente || out.Estado != alertas.Activa {
		t.Fatalf("%+v %v", out, err)
	}
	malaDir, malUmbral, malEstado := alertas.Direccion("X"), d("-1"), alertas.Disparada
	for _, c := range []alertas.CambiosRegla{{Direccion: &malaDir}, {Umbral: &malUmbral}, {Estado: &malEstado}} {
		if _, err := r.Aplicar(c); err == nil {
			t.Errorf("%+v debió fallar", c)
		}
	}
}

func TestEventoAlertaDisparada(t *testing.T) {
	r := alertas.Regla{ID: uuid.New(), UsuarioID: uuid.New(), Ticker: "AAPL", Direccion: alertas.Sobre, Umbral: d("230.5"), Recurrente: false}
	en := time.Date(2026, 11, 9, 15, 0, 0, 0, time.UTC)
	ev, err := alertas.EventoAlertaDisparada(r, alertas.Disparo{ID: uuid.New(), ReglaID: r.ID, Precio: d("231.45"), OcurridoEn: en})
	if err != nil {
		t.Fatal(err)
	}
	var cuerpo map[string]any
	if err := json.Unmarshal(ev.Payload, &cuerpo); err != nil {
		t.Fatal(err)
	}
	quiere := map[string]any{
		"eventId": ev.ID.String(), "tipo": "AlertaDisparada", "version": float64(1), "productor": "ms07",
		"ocurridoEn": "2026-11-09T15:00:00Z", "reglaId": r.ID.String(), "usuarioId": r.UsuarioID.String(),
		"ticker": "AAPL", "direccion": "SOBRE", "umbral": "230.5", "precio": "231.45", "recurrente": false,
	}
	for k, v := range quiere {
		if cuerpo[k] != v {
			t.Errorf("%s = %v, se esperaba %v", k, cuerpo[k], v)
		}
	}
	if ev.Tipo != alertas.TipoAlertaDisparada || !ev.CreadoEn.Equal(en) {
		t.Fatalf("%+v", ev)
	}
}

type entorno struct {
	s       *alertas.Servicio
	repo    *pruebas.Repositorio
	idx     *indice.Memoria
	ahora   time.Time
	avisos  *atomic.Int32
	usuario uuid.UUID
}

func nuevo(t *testing.T, cat alertas.Catalogo, cfg alertas.Config) *entorno {
	t.Helper()
	e := &entorno{repo: pruebas.NuevoRepositorio(), idx: indice.NuevaMemoria(), avisos: new(atomic.Int32),
		ahora: time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC), usuario: uuid.New()}
	e.s = alertas.NuevoServicio(e.repo, e.idx, cat, cfg,
		alertas.ConReloj(func() time.Time { return e.ahora }),
		alertas.ConAvisoCambios(func() { e.avisos.Add(1) }))
	return e
}

func (e *entorno) crear(t *testing.T, ticker string, dir alertas.Direccion, umbral string, recurrente bool) alertas.Regla {
	t.Helper()
	r, err := e.s.Crear(context.Background(), e.usuario, alertas.NuevaRegla{Ticker: ticker, Direccion: dir, Umbral: d(umbral), Recurrente: recurrente})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCrearYListar(t *testing.T) {
	e := nuevo(t, pruebas.Catalogo{}, alertas.ConfigPorDefecto())
	r := e.crear(t, "aapl", "sobre", "230.5", false)
	if r.Ticker != "AAPL" || r.Direccion != alertas.Sobre || r.Estado != alertas.Activa || !r.CreadaEn.Equal(e.ahora) {
		t.Fatalf("%+v", r)
	}
	if e.avisos.Load() != 1 {
		t.Fatal("debió avisar el cambio de tickers")
	}
	lista, err := e.s.Listar(context.Background(), e.usuario)
	if err != nil || len(lista) != 1 {
		t.Fatal(lista, err)
	}
	otro, _ := e.s.Listar(context.Background(), uuid.New())
	if len(otro) != 0 {
		t.Fatal("otro usuario no ve las reglas")
	}
	tickers, _ := e.s.TickersActivos(context.Background())
	if len(tickers) != 1 || tickers[0] != "AAPL" {
		t.Fatal(tickers)
	}
	if e.s.Config().MaxActivasPorUsuario != 50 {
		t.Fatal("config")
	}
}

func TestCrearValidaYRespetaElLimite(t *testing.T) {
	cfg := alertas.ConfigPorDefecto()
	cfg.MaxActivasPorUsuario = 1
	e := nuevo(t, pruebas.Catalogo{Desconocidos: map[string]bool{"ZZZZ": true}}, cfg)
	ctx := context.Background()
	malas := []alertas.NuevaRegla{
		{Ticker: "1X", Direccion: alertas.Sobre, Umbral: d("1")},
		{Ticker: "AAPL", Direccion: "X", Umbral: d("1")},
		{Ticker: "AAPL", Direccion: alertas.Bajo, Umbral: d("0")},
	}
	for _, n := range malas {
		if _, err := e.s.Crear(ctx, e.usuario, n); !errors.Is(err, alertas.ErrDatosInvalidos) {
			t.Errorf("%+v: %v", n, err)
		}
	}
	if _, err := e.s.Crear(ctx, e.usuario, alertas.NuevaRegla{Ticker: "ZZZZ", Direccion: alertas.Sobre, Umbral: d("1")}); !errors.Is(err, alertas.ErrTickerNoEncontrado) {
		t.Fatal(err)
	}
	e.crear(t, "AAPL", alertas.Sobre, "1", false)
	if _, err := e.s.Crear(ctx, e.usuario, alertas.NuevaRegla{Ticker: "MSFT", Direccion: alertas.Sobre, Umbral: d("1")}); !errors.Is(err, alertas.ErrLimiteReglas) {
		t.Fatal(err)
	}
}

func TestCrearSinMS03AceptaLaRegla(t *testing.T) {
	e := nuevo(t, pruebas.Catalogo{Falla: pruebas.ErrFalla}, alertas.ConfigPorDefecto())
	e.crear(t, "AAPL", alertas.Sobre, "1", false)
	sinCatalogo := nuevo(t, nil, alertas.ConfigPorDefecto())
	sinCatalogo.crear(t, "AAPL", alertas.Sobre, "1", false)
}

func TestDispararUnaVez(t *testing.T) {
	e := nuevo(t, nil, alertas.ConfigPorDefecto())
	ctx := context.Background()
	sobre := e.crear(t, "AAPL", alertas.Sobre, "230", false)
	e.crear(t, "AAPL", alertas.Bajo, "200", false)
	if n, _ := e.s.ProcesarTick(ctx, "AAPL", d("229.99")); n != 0 {
		t.Fatal("no debió dispararse")
	}
	if n, _ := e.s.ProcesarTick(ctx, "AAPL", d("0")); n != 0 {
		t.Fatal("un precio no positivo se ignora")
	}
	n, err := e.s.ProcesarTick(ctx, "AAPL", d("230.01"))
	if err != nil || n != 1 || len(e.repo.Eventos) != 1 {
		t.Fatal(n, err, len(e.repo.Eventos))
	}
	// No recurrente: queda DISPARADA y sale del índice.
	if n, _ := e.s.ProcesarTick(ctx, "AAPL", d("240")); n != 0 {
		t.Fatal("no debió dispararse dos veces")
	}
	lista, _ := e.s.Listar(ctx, e.usuario)
	for _, r := range lista {
		if r.ID == sobre.ID && (r.Estado != alertas.Disparada || r.Disparos != 1 || r.UltimoDisparoEn == nil) {
			t.Fatalf("%+v", r)
		}
	}
	hist, err := e.s.Historial(ctx, e.usuario, sobre.ID)
	if err != nil || len(hist) != 1 || !hist[0].Precio.Equal(d("230.01")) {
		t.Fatal(hist, err)
	}
	// Reactivar la vuelve al índice.
	activa := alertas.Activa
	if _, err := e.s.Actualizar(ctx, e.usuario, sobre.ID, alertas.CambiosRegla{Estado: &activa}); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.s.ProcesarTick(ctx, "AAPL", d("231")); n != 1 {
		t.Fatal("reactivada debió dispararse", n)
	}
}

func TestDispararRecurrenteConEnfriamiento(t *testing.T) {
	cfg := alertas.ConfigPorDefecto()
	cfg.Enfriamiento = 10 * time.Minute
	e := nuevo(t, nil, cfg)
	ctx := context.Background()
	e.crear(t, "MSFT", alertas.Bajo, "400", true)
	if n, _ := e.s.ProcesarTick(ctx, "MSFT", d("399")); n != 1 {
		t.Fatal("primer disparo")
	}
	e.ahora = e.ahora.Add(5 * time.Minute)
	if n, _ := e.s.ProcesarTick(ctx, "MSFT", d("398")); n != 0 {
		t.Fatal("en enfriamiento no se repite")
	}
	e.ahora = e.ahora.Add(6 * time.Minute)
	if n, _ := e.s.ProcesarTick(ctx, "MSFT", d("397")); n != 1 {
		t.Fatal("después del enfriamiento se repite")
	}
	if len(e.repo.Eventos) != 2 {
		t.Fatal(len(e.repo.Eventos))
	}
}

func TestEnfriamientoDesdeLaBase(t *testing.T) {
	// Otra instancia disparó la regla: este servicio no lo sabe, pero db01 lo frena
	// y devuelve hasta cuándo, para no consultar en cada tick.
	cfg := alertas.ConfigPorDefecto()
	e := nuevo(t, nil, cfg)
	ctx := context.Background()
	r := e.crear(t, "MSFT", alertas.Bajo, "400", true)
	if _, err := e.repo.Disparar(ctx, r.ID, d("399"), e.ahora, cfg.Enfriamiento); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.s.ProcesarTick(ctx, "MSFT", d("398")); n != 0 {
		t.Fatal("en enfriamiento")
	}
	if n, _ := e.s.ProcesarTick(ctx, "MSFT", d("398")); n != 0 {
		t.Fatal("en enfriamiento (atajo en memoria)")
	}
}

func TestActualizarEliminarYReindexar(t *testing.T) {
	e := nuevo(t, nil, alertas.ConfigPorDefecto())
	ctx := context.Background()
	r := e.crear(t, "AAPL", alertas.Sobre, "100", false)
	if _, err := e.s.Actualizar(ctx, e.usuario, r.ID, alertas.CambiosRegla{}); !errors.Is(err, alertas.ErrDatosInvalidos) {
		t.Fatal("sin cambios debió fallar", err)
	}
	pausada := alertas.Pausada
	out, err := e.s.Actualizar(ctx, e.usuario, r.ID, alertas.CambiosRegla{Estado: &pausada})
	if err != nil || out.Estado != alertas.Pausada {
		t.Fatal(out, err)
	}
	if n, _ := e.s.ProcesarTick(ctx, "AAPL", d("150")); n != 0 {
		t.Fatal("pausada no se evalúa")
	}
	mal := d("-3")
	if _, err := e.s.Actualizar(ctx, e.usuario, r.ID, alertas.CambiosRegla{Umbral: &mal}); !errors.Is(err, alertas.ErrDatosInvalidos) {
		t.Fatal(err)
	}
	if _, err := e.s.Actualizar(ctx, uuid.New(), r.ID, alertas.CambiosRegla{Estado: &pausada}); !errors.Is(err, alertas.ErrNoEncontrada) {
		t.Fatal(err)
	}
	if _, err := e.s.Historial(ctx, uuid.New(), r.ID); !errors.Is(err, alertas.ErrNoEncontrada) {
		t.Fatal(err)
	}
	e.crear(t, "MSFT", alertas.Bajo, "50", false)
	res, err := e.s.Reindexar(ctx)
	if err != nil || res.Reglas != 1 || res.Tickers != 1 {
		t.Fatal(res, err)
	}
	if err := e.s.Eliminar(ctx, e.usuario, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Eliminar(ctx, e.usuario, r.ID); !errors.Is(err, alertas.ErrNoEncontrada) {
		t.Fatal(err)
	}
}

func TestReglaBorradaSeLimpiaDelIndice(t *testing.T) {
	e := nuevo(t, nil, alertas.ConfigPorDefecto())
	ctx := context.Background()
	r := e.crear(t, "AAPL", alertas.Sobre, "100", false)
	// Se borra en db01 sin pasar por el servicio (otra instancia).
	if err := e.repo.Eliminar(ctx, e.usuario, r.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.s.ProcesarTick(ctx, "AAPL", d("150")); n != 0 {
		t.Fatal("no existe")
	}
	ids, _ := e.idx.Candidatas(ctx, "AAPL", d("150"))
	if len(ids) != 0 {
		t.Fatal("debió salir del índice")
	}
}

func TestErroresDeInfraestructura(t *testing.T) {
	e := nuevo(t, nil, alertas.ConfigPorDefecto())
	ctx := context.Background()
	e.crear(t, "AAPL", alertas.Sobre, "100", false)
	e.repo.Falla = pruebas.ErrFalla
	if n, err := e.s.ProcesarTick(ctx, "AAPL", d("150")); n != 0 || err != nil {
		t.Fatal("un error de db01 en un disparo se registra y sigue", n, err)
	}
	if _, err := e.s.Reindexar(ctx); !errors.Is(err, pruebas.ErrFalla) {
		t.Fatal(err)
	}
	if _, err := e.s.Crear(ctx, e.usuario, alertas.NuevaRegla{Ticker: "X", Direccion: alertas.Sobre, Umbral: d("1")}); !errors.Is(err, pruebas.ErrFalla) {
		t.Fatal(err)
	}
	if err := e.s.Eliminar(ctx, e.usuario, uuid.New()); !errors.Is(err, pruebas.ErrFalla) {
		t.Fatal(err)
	}
	pausada := alertas.Pausada
	if _, err := e.s.Actualizar(ctx, e.usuario, uuid.New(), alertas.CambiosRegla{Estado: &pausada}); !errors.Is(err, pruebas.ErrFalla) {
		t.Fatal(err)
	}
}

// indiceRoto falla en todo: el servicio sigue (db01 manda) y el índice se corrige al reindexar.
type indiceRoto struct{}

func (indiceRoto) Agregar(context.Context, alertas.Regla) error { return pruebas.ErrFalla }
func (indiceRoto) Quitar(context.Context, alertas.Regla) error  { return pruebas.ErrFalla }
func (indiceRoto) Candidatas(context.Context, string, decimal.Decimal) ([]uuid.UUID, error) {
	return nil, pruebas.ErrFalla
}
func (indiceRoto) Reconstruir(context.Context, []alertas.Regla) error { return pruebas.ErrFalla }

func TestIndiceCaido(t *testing.T) {
	repo := pruebas.NuevoRepositorio()
	s := alertas.NuevoServicio(repo, indiceRoto{}, nil, alertas.ConfigPorDefecto())
	ctx := context.Background()
	u := uuid.New()
	r, err := s.Crear(ctx, u, alertas.NuevaRegla{Ticker: "AAPL", Direccion: alertas.Sobre, Umbral: d("1")})
	if err != nil {
		t.Fatal("db01 guardó: la regla se crea aunque falle el índice", err)
	}
	pausada := alertas.Pausada
	if _, err := s.Actualizar(ctx, u, r.ID, alertas.CambiosRegla{Estado: &pausada}); err != nil {
		t.Fatal(err)
	}
	if err := s.Eliminar(ctx, u, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcesarTick(ctx, "AAPL", d("2")); err == nil {
		t.Fatal("el error del índice se informa")
	}
	if _, err := s.Reindexar(ctx); err == nil {
		t.Fatal("el error del índice se informa")
	}
}
