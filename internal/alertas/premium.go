package alertas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Eventos de ms11 que consume ms07 (cola ms07.eventos).
const (
	TipoSuscripcionActivada  = "SuscripcionActivada"
	TipoSuscripcionCancelada = "SuscripcionCancelada"
)

// ErrEventoInvalido: el cuerpo no es un evento de suscripción utilizable (va a la DLQ).
var ErrEventoInvalido = errors.New("evento de suscripción inválido")

// AccionPremium es lo que un evento de suscripción le hace a las reglas del usuario.
type AccionPremium int

// Acciones posibles.
const (
	// SinCambio: el evento no cambia el acceso (p. ej. cancelación programada: sigue
	// premium hasta periodoFin).
	SinCambio AccionPremium = iota
	// PausarReglas: el usuario dejó de ser premium; sus reglas ACTIVA pasan a PAUSADA
	// marcadas como pausadas por el sistema.
	PausarReglas
	// ReanudarReglas: volvió a ser premium; las reglas que pausó el sistema vuelven a ACTIVA.
	ReanudarReglas
)

// EventoSuscripcion es E20 SuscripcionActivada o E21 SuscripcionCancelada de ms11.
type EventoSuscripcion struct {
	EventID         uuid.UUID
	Tipo            string
	UsuarioID       uuid.UUID
	OcurridoEn      time.Time
	PeriodoFin      *time.Time
	CancelarAlFinal bool
}

// ParsearEventoSuscripcion lee el sobre común y los campos de E20/E21. Devuelve
// ok=false (sin error) si el tipo no es de suscripción.
func ParsearEventoSuscripcion(cuerpo []byte) (EventoSuscripcion, bool, error) {
	var crudo struct {
		EventID         string  `json:"eventId"`
		Tipo            string  `json:"tipo"`
		UsuarioID       string  `json:"usuarioId"`
		OcurridoEn      string  `json:"ocurridoEn"`
		PeriodoFin      *string `json:"periodoFin"`
		CancelarAlFinal bool    `json:"cancelarAlFinal"`
	}
	if err := json.Unmarshal(cuerpo, &crudo); err != nil {
		return EventoSuscripcion{}, false, fmt.Errorf("%w: el cuerpo no es un objeto JSON", ErrEventoInvalido)
	}
	if crudo.Tipo != TipoSuscripcionActivada && crudo.Tipo != TipoSuscripcionCancelada {
		return EventoSuscripcion{}, false, nil
	}
	ev := EventoSuscripcion{Tipo: crudo.Tipo, CancelarAlFinal: crudo.CancelarAlFinal}
	var err error
	if ev.EventID, err = uuid.Parse(crudo.EventID); err != nil {
		return ev, false, fmt.Errorf("%w: eventId inválido", ErrEventoInvalido)
	}
	if ev.UsuarioID, err = uuid.Parse(crudo.UsuarioID); err != nil {
		return ev, false, fmt.Errorf("%w: usuarioId inválido", ErrEventoInvalido)
	}
	if ev.OcurridoEn, err = time.Parse(time.RFC3339Nano, crudo.OcurridoEn); err != nil {
		return ev, false, fmt.Errorf("%w: ocurridoEn inválido", ErrEventoInvalido)
	}
	if crudo.PeriodoFin != nil && *crudo.PeriodoFin != "" {
		fin, err := time.Parse(time.RFC3339Nano, *crudo.PeriodoFin)
		if err != nil {
			return ev, false, fmt.Errorf("%w: periodoFin inválido", ErrEventoInvalido)
		}
		ev.PeriodoFin = &fin
	}
	return ev, true, nil
}

// Accion decide el efecto del evento. Una cancelación programada
// (cancelarAlFinal=true) no pausa: el usuario pagó hasta periodoFin y ms11 manda
// otra SuscripcionCancelada con cancelarAlFinal=false cuando la suscripción termina.
func (e EventoSuscripcion) Accion(ahora time.Time) AccionPremium {
	switch e.Tipo {
	case TipoSuscripcionActivada:
		return ReanudarReglas
	case TipoSuscripcionCancelada:
		if e.CancelarAlFinal && e.PeriodoFin != nil && e.PeriodoFin.After(ahora) {
			return SinCambio
		}
		return PausarReglas
	}
	return SinCambio
}

// ResultadoSuscripcion dice qué hizo el repositorio con un evento de suscripción.
type ResultadoSuscripcion struct {
	// Repetido: el eventId ya se había procesado.
	Repetido bool
	// Antiguo: ya se aplicó un evento más nuevo de ese usuario.
	Antiguo bool
	// Cambiadas son las reglas que cambiaron de estado, ya con el estado nuevo.
	Cambiadas []Regla
}

// RepositorioSuscripciones aplica los eventos de ms11 en db01.
type RepositorioSuscripciones interface {
	// AplicarSuscripcion registra el evento (inbox), descarta los repetidos y los
	// más viejos que el último aplicado del usuario y, en la misma transacción,
	// pausa o reanuda sus reglas según la acción.
	AplicarSuscripcion(ctx context.Context, ev EventoSuscripcion, accion AccionPremium, en time.Time) (ResultadoSuscripcion, error)
}

// ConSuscripciones registra el repositorio de los eventos de ms11.
func ConSuscripciones(r RepositorioSuscripciones) Opcion {
	return func(s *Servicio) { s.suscripciones = r }
}

// ProcesarSuscripcion aplica un evento de ms11 a las reglas del usuario y ajusta
// el índice: las pausadas salen de la evaluación y las reanudadas vuelven.
func (s *Servicio) ProcesarSuscripcion(ctx context.Context, ev EventoSuscripcion) (ResultadoSuscripcion, error) {
	if s.suscripciones == nil {
		return ResultadoSuscripcion{}, errors.New("sin repositorio de suscripciones")
	}
	ahora := s.ahora().UTC()
	accion := ev.Accion(ahora)
	res, err := s.suscripciones.AplicarSuscripcion(ctx, ev, accion, ahora)
	if err != nil {
		return res, err
	}
	for _, r := range res.Cambiadas {
		s.olvidarEnfriamiento(r.ID)
		if r.EnIndice() {
			if err := s.indice.Agregar(ctx, r); err != nil {
				s.log.Warn("no se pudo agregar la regla reanudada al índice", "regla", r.ID, "error", err)
			}
		} else if err := s.indice.Quitar(ctx, r); err != nil {
			s.log.Warn("no se pudo quitar la regla pausada del índice", "regla", r.ID, "error", err)
		}
	}
	if len(res.Cambiadas) > 0 {
		s.alCambiar()
	}
	s.log.Info("evento de suscripción aplicado", "tipo", ev.Tipo, "usuario", ev.UsuarioID,
		"repetido", res.Repetido, "antiguo", res.Antiguo, "reglas", len(res.Cambiadas))
	return res, nil
}
