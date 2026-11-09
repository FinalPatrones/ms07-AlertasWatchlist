// Package alertas es el dominio de ms07: reglas de alerta de precio, sus
// disparos y el evento AlertaDisparada (E19). No conoce HTTP, PostgreSQL, Redis
// ni RabbitMQ: los usa por los puertos de puertos.go.
package alertas

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Direccion de la regla: SOBRE se cumple con precio >= umbral; BAJO, con precio <= umbral.
type Direccion string

// Direcciones válidas.
const (
	Sobre Direccion = "SOBRE"
	Bajo  Direccion = "BAJO"
)

// Estado de una regla.
type Estado string

// Estados de una regla. DISPARADA es una regla no recurrente que ya se cumplió:
// sale del índice y vuelve con PATCH estado=ACTIVA.
const (
	Activa    Estado = "ACTIVA"
	Pausada   Estado = "PAUSADA"
	Disparada Estado = "DISPARADA"
)

// Límites de los datos de una regla.
const (
	// DecimalesUmbral: numeric(18,4) en db01.
	DecimalesUmbral = 4
	maxLargoTicker  = 10
)

// UmbralMaximo es el mayor umbral aceptado (cabe en numeric(18,4)).
var UmbralMaximo = decimal.NewFromInt(1_000_000_000)

// Errores del dominio. La API los traduce a códigos HTTP.
var (
	ErrDatosInvalidos     = errors.New("datos inválidos")
	ErrNoEncontrada       = errors.New("regla no encontrada")
	ErrLimiteReglas       = errors.New("límite de reglas activas")
	ErrTickerNoEncontrado = errors.New("ticker no encontrado")
)

// ErrorValidacion detalla un dato inválido; errors.Is(err, ErrDatosInvalidos) es true.
type ErrorValidacion struct{ Mensaje string }

func (e *ErrorValidacion) Error() string { return e.Mensaje }

// Unwrap permite errors.Is(err, ErrDatosInvalidos).
func (e *ErrorValidacion) Unwrap() error { return ErrDatosInvalidos }

func invalido(formato string, args ...any) error {
	return &ErrorValidacion{Mensaje: fmt.Sprintf(formato, args...)}
}

// Regla es una regla de alerta de precio de un usuario.
type Regla struct {
	ID            uuid.UUID
	UsuarioID     uuid.UUID
	Ticker        string
	Direccion     Direccion
	Umbral        decimal.Decimal
	Recurrente    bool
	Estado        Estado
	CreadaEn      time.Time
	ActualizadaEn time.Time
	// UltimoDisparoEn y Disparos se calculan desde disparo_alerta (no se guardan en la regla).
	UltimoDisparoEn *time.Time
	Disparos        int
}

// Cumple dice si el precio cumple la condición de la regla (con toda la precisión decimal).
func (r Regla) Cumple(precio decimal.Decimal) bool {
	if r.Direccion == Sobre {
		return precio.GreaterThanOrEqual(r.Umbral)
	}
	return precio.LessThanOrEqual(r.Umbral)
}

// EnIndice dice si la regla debe estar en el índice de evaluación (db05).
func (r Regla) EnIndice() bool { return r.Estado == Activa }

// Disparo es una vez que una regla se cumplió.
type Disparo struct {
	ID         uuid.UUID
	ReglaID    uuid.UUID
	Precio     decimal.Decimal
	OcurridoEn time.Time
}

// NuevaRegla son los datos con que un usuario crea una regla.
type NuevaRegla struct {
	Ticker     string
	Direccion  Direccion
	Umbral     decimal.Decimal
	Recurrente bool
}

// CambiosRegla son los campos que se pueden editar; nil = sin cambio.
type CambiosRegla struct {
	Direccion  *Direccion
	Umbral     *decimal.Decimal
	Recurrente *bool
	// Estado solo admite ACTIVA (reanudar o reactivar) y PAUSADA.
	Estado *Estado
}

// Vacio dice si no hay nada que cambiar.
func (c CambiosRegla) Vacio() bool {
	return c.Direccion == nil && c.Umbral == nil && c.Recurrente == nil && c.Estado == nil
}

// NormalizarTicker valida el símbolo igual que ms03 (letras A-Z y punto, empieza
// por letra, de 1 a 10 caracteres) y lo devuelve en mayúsculas.
func NormalizarTicker(crudo string) (string, error) {
	t := strings.ToUpper(strings.TrimSpace(crudo))
	if t == "" || len(t) > maxLargoTicker || t[0] < 'A' || t[0] > 'Z' {
		return "", invalido("ticker inválido %q: letras y punto, de 1 a %d caracteres", crudo, maxLargoTicker)
	}
	for _, c := range t {
		if (c < 'A' || c > 'Z') && c != '.' {
			return "", invalido("ticker inválido %q: letras y punto, de 1 a %d caracteres", crudo, maxLargoTicker)
		}
	}
	return t, nil
}

// ValidarDireccion acepta SOBRE o BAJO (sin distinguir mayúsculas).
func ValidarDireccion(crudo string) (Direccion, error) {
	d := Direccion(strings.ToUpper(strings.TrimSpace(crudo)))
	if d != Sobre && d != Bajo {
		return "", invalido("direccion inválida %q: SOBRE o BAJO", crudo)
	}
	return d, nil
}

// ValidarUmbral exige 0 < umbral <= 1.000.000.000 con a lo sumo 4 decimales.
func ValidarUmbral(u decimal.Decimal) error {
	if !u.IsPositive() || u.GreaterThan(UmbralMaximo) {
		return invalido("umbral fuera de rango: mayor que 0 y hasta %s", UmbralMaximo)
	}
	if !u.Equal(u.Round(DecimalesUmbral)) {
		return invalido("umbral con más de %d decimales", DecimalesUmbral)
	}
	return nil
}

// ValidarEstadoPedido: un usuario solo puede pedir ACTIVA o PAUSADA.
func ValidarEstadoPedido(crudo string) (Estado, error) {
	e := Estado(strings.ToUpper(strings.TrimSpace(crudo)))
	if e != Activa && e != Pausada {
		return "", invalido("estado inválido %q: ACTIVA o PAUSADA", crudo)
	}
	return e, nil
}

// Aplicar devuelve la regla con los cambios validados.
func (r Regla) Aplicar(c CambiosRegla) (Regla, error) {
	if c.Direccion != nil {
		d, err := ValidarDireccion(string(*c.Direccion))
		if err != nil {
			return r, err
		}
		r.Direccion = d
	}
	if c.Umbral != nil {
		if err := ValidarUmbral(*c.Umbral); err != nil {
			return r, err
		}
		r.Umbral = *c.Umbral
	}
	if c.Recurrente != nil {
		r.Recurrente = *c.Recurrente
	}
	if c.Estado != nil {
		e, err := ValidarEstadoPedido(string(*c.Estado))
		if err != nil {
			return r, err
		}
		r.Estado = e
	}
	return r, nil
}

// TipoAlertaDisparada es el tipo del evento E19 y su clave de enrutamiento.
const TipoAlertaDisparada = "AlertaDisparada"

// Productor es el valor de "productor" en el sobre de los eventos.
const Productor = "ms07"

// EventoSalida es un evento listo para el outbox.
type EventoSalida struct {
	ID       uuid.UUID
	Tipo     string
	Payload  []byte
	CreadoEn time.Time
}

// alertaDisparadaJSON es el contrato E19 (docs/arquitectura/contratos-eventos.md):
// sobre + reglaId, usuarioId, ticker, direccion, umbral, precio y recurrente.
// Los montos van como texto decimal.
type alertaDisparadaJSON struct {
	EventID    string `json:"eventId"`
	Tipo       string `json:"tipo"`
	Version    int    `json:"version"`
	Productor  string `json:"productor"`
	OcurridoEn string `json:"ocurridoEn"`
	ReglaID    string `json:"reglaId"`
	UsuarioID  string `json:"usuarioId"`
	Ticker     string `json:"ticker"`
	Direccion  string `json:"direccion"`
	Umbral     string `json:"umbral"`
	Precio     string `json:"precio"`
	Recurrente bool   `json:"recurrente"`
}

// EventoAlertaDisparada arma el evento E19 de un disparo.
func EventoAlertaDisparada(r Regla, d Disparo) (EventoSalida, error) {
	id := uuid.New()
	payload, err := json.Marshal(alertaDisparadaJSON{
		EventID:    id.String(),
		Tipo:       TipoAlertaDisparada,
		Version:    1,
		Productor:  Productor,
		OcurridoEn: d.OcurridoEn.UTC().Format(time.RFC3339Nano),
		ReglaID:    r.ID.String(),
		UsuarioID:  r.UsuarioID.String(),
		Ticker:     r.Ticker,
		Direccion:  string(r.Direccion),
		Umbral:     r.Umbral.String(),
		Precio:     d.Precio.String(),
		Recurrente: r.Recurrente,
	})
	if err != nil {
		return EventoSalida{}, fmt.Errorf("serializar %s: %w", TipoAlertaDisparada, err)
	}
	return EventoSalida{ID: id, Tipo: TipoAlertaDisparada, Payload: payload, CreadoEn: d.OcurridoEn}, nil
}
