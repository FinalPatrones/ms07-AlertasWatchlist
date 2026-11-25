package alertas_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/indice"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/pruebas"
)

func cuerpoSuscripcion(tipo string, usuario uuid.UUID, ocurrido time.Time, extra string) []byte {
	return fmt.Appendf(nil, `{"eventId":%q,"tipo":%q,"version":1,"productor":"ms11","ocurridoEn":%q,
		"usuarioId":%q,"suscripcionId":%q,"plan":"MENSUAL"%s}`,
		uuid.NewString(), tipo, ocurrido.UTC().Format(time.RFC3339Nano), usuario, uuid.NewString(), extra)
}

func TestParsearEventoSuscripcion(t *testing.T) {
	u := uuid.New()
	ahora := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	ev, ok, err := alertas.ParsearEventoSuscripcion(cuerpoSuscripcion(alertas.TipoSuscripcionCancelada, u, ahora,
		`,"periodoFin":"2026-12-24T12:00:00Z","cancelarAlFinal":true,"motivo":"cancellation_requested"`))
	if err != nil || !ok || ev.UsuarioID != u || !ev.CancelarAlFinal || ev.PeriodoFin == nil || !ev.OcurridoEn.Equal(ahora) {
		t.Fatalf("%+v %v %v", ev, ok, err)
	}
	if _, ok, err := alertas.ParsearEventoSuscripcion([]byte(`{"tipo":"PagoFallido"}`)); ok || err != nil {
		t.Fatal("un tipo ajeno se ignora sin error", ok, err)
	}
	malos := [][]byte{
		[]byte(`no es json`),
		[]byte(`{"tipo":"SuscripcionActivada","eventId":"x"}`),
		fmt.Appendf(nil, `{"tipo":"SuscripcionActivada","eventId":%q,"usuarioId":"x"}`, uuid.NewString()),
		fmt.Appendf(nil, `{"tipo":"SuscripcionActivada","eventId":%q,"usuarioId":%q,"ocurridoEn":"ayer"}`, uuid.NewString(), u),
		cuerpoSuscripcion(alertas.TipoSuscripcionActivada, u, ahora, `,"periodoFin":"pronto"`),
	}
	for _, m := range malos {
		if _, _, err := alertas.ParsearEventoSuscripcion(m); !errors.Is(err, alertas.ErrEventoInvalido) {
			t.Errorf("%s debió ser inválido: %v", m, err)
		}
	}
}

func TestAccionPremium(t *testing.T) {
	ahora := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	futuro, pasado := ahora.Add(24*time.Hour), ahora.Add(-time.Hour)
	casos := []struct {
		ev   alertas.EventoSuscripcion
		want alertas.AccionPremium
	}{
		{alertas.EventoSuscripcion{Tipo: alertas.TipoSuscripcionActivada, PeriodoFin: &futuro}, alertas.ReanudarReglas},
		// Cancelación programada: sigue premium hasta periodoFin.
		{alertas.EventoSuscripcion{Tipo: alertas.TipoSuscripcionCancelada, CancelarAlFinal: true, PeriodoFin: &futuro}, alertas.SinCambio},
		{alertas.EventoSuscripcion{Tipo: alertas.TipoSuscripcionCancelada, CancelarAlFinal: true, PeriodoFin: &pasado}, alertas.PausarReglas},
		{alertas.EventoSuscripcion{Tipo: alertas.TipoSuscripcionCancelada, CancelarAlFinal: false, PeriodoFin: &futuro}, alertas.PausarReglas},
		{alertas.EventoSuscripcion{Tipo: "Otro"}, alertas.SinCambio},
	}
	for i, c := range casos {
		if got := c.ev.Accion(ahora); got != c.want {
			t.Errorf("caso %d: %v, se esperaba %v", i, got, c.want)
		}
	}
}

// suscripcionesFalsas aplica los eventos sobre el repositorio en memoria.
type suscripcionesFalsas struct {
	repo    *pruebas.Repositorio
	vistos  map[uuid.UUID]bool
	falla   error
	ultimo  alertas.AccionPremium
	antiguo bool
}

func (f *suscripcionesFalsas) AplicarSuscripcion(ctx context.Context, ev alertas.EventoSuscripcion, accion alertas.AccionPremium,
	en time.Time) (alertas.ResultadoSuscripcion, error) {
	if f.falla != nil {
		return alertas.ResultadoSuscripcion{}, f.falla
	}
	if f.vistos[ev.EventID] {
		return alertas.ResultadoSuscripcion{Repetido: true}, nil
	}
	f.vistos[ev.EventID] = true
	if f.antiguo {
		return alertas.ResultadoSuscripcion{Antiguo: true}, nil
	}
	f.ultimo = accion
	reglas, _ := f.repo.Listar(ctx, ev.UsuarioID)
	var res alertas.ResultadoSuscripcion
	for _, r := range reglas {
		switch {
		case accion == alertas.PausarReglas && r.Estado == alertas.Activa:
			r.Estado = alertas.Pausada
		case accion == alertas.ReanudarReglas && r.Estado == alertas.Pausada:
			r.Estado = alertas.Activa
		default:
			continue
		}
		r.ActualizadaEn = en
		if err := f.repo.Guardar(ctx, r, 0); err != nil {
			return res, err
		}
		res.Cambiadas = append(res.Cambiadas, r)
	}
	return res, nil
}

func TestProcesarSuscripcion(t *testing.T) {
	ctx := context.Background()
	repo := pruebas.NuevoRepositorio()
	idx := indice.NuevaMemoria()
	falsas := &suscripcionesFalsas{repo: repo, vistos: map[uuid.UUID]bool{}}
	avisos := 0
	ahora := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	s := alertas.NuevoServicio(repo, idx, nil, alertas.ConfigPorDefecto(), alertas.ConReloj(func() time.Time { return ahora }),
		alertas.ConSuscripciones(falsas), alertas.ConAvisoCambios(func() { avisos++ }))
	u := uuid.New()
	r, err := s.Crear(ctx, u, alertas.NuevaRegla{Ticker: "AAPL", Direccion: alertas.Sobre, Umbral: d("200")})
	if err != nil {
		t.Fatal(err)
	}
	if ids, _ := idx.Candidatas(ctx, "AAPL", d("250")); len(ids) != 1 {
		t.Fatal("la regla nueva está en el índice")
	}

	fin := ahora.Add(-time.Minute)
	cancelada := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionCancelada, UsuarioID: u,
		OcurridoEn: ahora, PeriodoFin: &fin}
	antes := avisos
	res, err := s.ProcesarSuscripcion(ctx, cancelada)
	if err != nil || len(res.Cambiadas) != 1 || res.Cambiadas[0].ID != r.ID || falsas.ultimo != alertas.PausarReglas {
		t.Fatalf("%+v %v", res, err)
	}
	if ids, _ := idx.Candidatas(ctx, "AAPL", d("250")); len(ids) != 0 {
		t.Fatal("la regla pausada sale del índice")
	}
	if avisos == antes {
		t.Fatal("se avisa al suscriptor de ticks")
	}
	if res, _ := s.ProcesarSuscripcion(ctx, cancelada); !res.Repetido {
		t.Fatal("el mismo evento no se aplica dos veces")
	}

	activada := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionActivada, UsuarioID: u, OcurridoEn: ahora}
	if res, err := s.ProcesarSuscripcion(ctx, activada); err != nil || len(res.Cambiadas) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if ids, _ := idx.Candidatas(ctx, "AAPL", d("250")); len(ids) != 1 {
		t.Fatal("la regla reanudada vuelve al índice")
	}

	falsas.antiguo = true
	antes = avisos
	if res, err := s.ProcesarSuscripcion(ctx, alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionCancelada,
		UsuarioID: u, OcurridoEn: ahora.Add(-time.Hour)}); err != nil || !res.Antiguo || avisos != antes {
		t.Fatal("un evento más viejo no cambia nada", res, err)
	}

	falsas.falla = errors.New("db01 caída")
	if _, err := s.ProcesarSuscripcion(ctx, activada); err == nil {
		t.Fatal("el error de db01 se devuelve para reintentar")
	}
	sin := alertas.NuevoServicio(repo, idx, nil, alertas.ConfigPorDefecto())
	if _, err := sin.ProcesarSuscripcion(ctx, activada); err == nil {
		t.Fatal("sin repositorio de suscripciones falla")
	}
}
