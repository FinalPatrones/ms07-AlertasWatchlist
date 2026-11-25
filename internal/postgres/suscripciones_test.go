package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

func TestAplicarSuscripcion(t *testing.T) {
	pool := base(t)
	repo := NuevoRepositorio(pool).ConMaxActivas(2)
	ctx := context.Background()
	u := uuid.New()
	t0 := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	activa := nuevaRegla(u, "AAPL", alertas.Sobre, "200", false, t0)
	otra := nuevaRegla(u, "MSFT", alertas.Bajo, "300", true, t0.Add(time.Minute))
	manual := nuevaRegla(u, "TSLA", alertas.Sobre, "100", false, t0.Add(2*time.Minute))
	for _, r := range []alertas.Regla{activa, otra, manual} {
		if err := repo.Crear(ctx, r, 0); err != nil {
			t.Fatal(err)
		}
	}
	// La pausa del usuario no la deshace el sistema.
	manual.Estado = alertas.Pausada
	if err := repo.Guardar(ctx, manual, 0); err != nil {
		t.Fatal(err)
	}
	ajena := nuevaRegla(uuid.New(), "AAPL", alertas.Sobre, "1", false, t0)
	if err := repo.Crear(ctx, ajena, 0); err != nil {
		t.Fatal(err)
	}

	cancelada := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionCancelada, UsuarioID: u, OcurridoEn: t0.Add(time.Hour)}
	res, err := repo.AplicarSuscripcion(ctx, cancelada, alertas.PausarReglas, t0.Add(time.Hour))
	if err != nil || res.Repetido || res.Antiguo || len(res.Cambiadas) != 2 || res.Cambiadas[0].Estado != alertas.Pausada {
		t.Fatalf("pausa las dos activas: %+v %v", res, err)
	}
	if r, _ := repo.Obtener(ctx, ajena.UsuarioID, ajena.ID); r.Estado != alertas.Activa {
		t.Fatal("no toca las reglas de otro usuario")
	}
	if res, _ := repo.AplicarSuscripcion(ctx, cancelada, alertas.PausarReglas, t0.Add(time.Hour)); !res.Repetido {
		t.Fatal("el mismo eventId no se aplica dos veces")
	}
	viejo := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionActivada, UsuarioID: u, OcurridoEn: t0}
	if res, _ := repo.AplicarSuscripcion(ctx, viejo, alertas.ReanudarReglas, t0.Add(time.Hour)); !res.Antiguo || len(res.Cambiadas) != 0 {
		t.Fatal("un evento más viejo que el último aplicado se descarta", res)
	}

	// Mientras no es premium crea otra regla (política Abierta): al reanudar se respeta el límite de 2.
	nueva := nuevaRegla(u, "NVDA", alertas.Sobre, "50", false, t0.Add(3*time.Hour))
	if err := repo.Crear(ctx, nueva, 0); err != nil {
		t.Fatal(err)
	}
	activada := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionActivada, UsuarioID: u, OcurridoEn: t0.Add(4 * time.Hour)}
	res, err = repo.AplicarSuscripcion(ctx, activada, alertas.ReanudarReglas, t0.Add(4*time.Hour))
	if err != nil || len(res.Cambiadas) != 1 || res.Cambiadas[0].ID != activa.ID || res.Cambiadas[0].Estado != alertas.Activa {
		t.Fatalf("reanuda la más antigua hasta el límite: %+v %v", res, err)
	}
	if r, _ := repo.Obtener(ctx, u, manual.ID); r.Estado != alertas.Pausada {
		t.Fatal("la pausada a mano sigue pausada")
	}
	if r, _ := repo.Obtener(ctx, u, otra.ID); r.Estado != alertas.Pausada {
		t.Fatal("la que no cupo sigue pausada")
	}

	// Liberado el cupo, el siguiente evento reanuda la que faltaba.
	if err := repo.Eliminar(ctx, u, nueva.ID); err != nil {
		t.Fatal(err)
	}
	renovada := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionActivada, UsuarioID: u, OcurridoEn: t0.Add(5 * time.Hour)}
	if res, err := repo.AplicarSuscripcion(ctx, renovada, alertas.ReanudarReglas, t0.Add(5*time.Hour)); err != nil ||
		len(res.Cambiadas) != 1 || res.Cambiadas[0].ID != otra.ID {
		t.Fatalf("%+v %v", res, err)
	}

	// Un cambio del usuario sobre una regla pausada por el sistema le quita la marca.
	pausa := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionCancelada, UsuarioID: u, OcurridoEn: t0.Add(6 * time.Hour)}
	if _, err := repo.AplicarSuscripcion(ctx, pausa, alertas.PausarReglas, t0.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	r, _ := repo.Obtener(ctx, u, activa.ID)
	r.Umbral = d("210")
	if err := repo.Guardar(ctx, r, 0); err != nil {
		t.Fatal(err)
	}
	otraVez := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionActivada, UsuarioID: u, OcurridoEn: t0.Add(7 * time.Hour)}
	res, _ = repo.AplicarSuscripcion(ctx, otraVez, alertas.ReanudarReglas, t0.Add(7*time.Hour))
	if len(res.Cambiadas) != 1 || res.Cambiadas[0].ID != otra.ID {
		t.Fatalf("la editada por el usuario no se reanuda sola: %+v", res)
	}
	sinCambio := alertas.EventoSuscripcion{EventID: uuid.New(), Tipo: alertas.TipoSuscripcionCancelada, UsuarioID: u, OcurridoEn: t0.Add(8 * time.Hour)}
	if res, err := repo.AplicarSuscripcion(ctx, sinCambio, alertas.SinCambio, t0.Add(8*time.Hour)); err != nil || len(res.Cambiadas) != 0 {
		t.Fatal(res, err)
	}
}
