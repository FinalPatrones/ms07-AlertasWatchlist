package eventos

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// ColaConsumo es la cola de ms07 en /soporte (SuscripcionActivada y
// SuscripcionCancelada de ms11). La crea inf05 con sus enlaces y su DLQ; ms07 no
// declara topología.
const ColaConsumo = "ms07.eventos"

// ErrInvalido: el evento no se puede usar; va a la DLQ sin reintentos.
var ErrInvalido = errors.New("evento inválido")

// Manejador aplica un evento. Devuelve un error que envuelve ErrInvalido si el
// cuerpo no sirve; cualquier otro error se reintenta.
type Manejador func(ctx context.Context, cuerpo []byte) error

// ConfigConsumidor del consumidor de ms07.eventos.
type ConfigConsumidor struct {
	URL string
	// Prefetch: mensajes sin confirmar a la vez.
	Prefetch int
	// Intentos de aplicar un evento antes de mandarlo a la DLQ.
	Intentos int
	// Espera antes del segundo intento; se duplica en cada uno.
	Espera time.Duration
	// Reconexion: espera antes de volver a conectar con inf02.
	Reconexion time.Duration
}

// Consumidor de ms07.eventos.
type Consumidor struct {
	cfg     ConfigConsumidor
	manejar Manejador
	log     *slog.Logger

	parada  chan struct{}
	detener sync.Once
}

// NuevoConsumidor con valores por defecto para lo que no venga en cfg.
func NuevoConsumidor(cfg ConfigConsumidor, manejar Manejador, log *slog.Logger) *Consumidor {
	if cfg.Prefetch <= 0 {
		cfg.Prefetch = 10
	}
	if cfg.Intentos <= 0 {
		cfg.Intentos = 3
	}
	if cfg.Espera <= 0 {
		cfg.Espera = 500 * time.Millisecond
	}
	if cfg.Reconexion <= 0 {
		cfg.Reconexion = 5 * time.Second
	}
	return &Consumidor{cfg: cfg, manejar: manejar, log: log, parada: make(chan struct{})}
}

// Detener termina Ejecutar (se puede llamar varias veces).
func (c *Consumidor) Detener() {
	c.detener.Do(func() { close(c.parada) })
}

// Ejecutar consume hasta Detener; si inf02 se cae o la cola no existe, vuelve a
// intentar cada cfg.Reconexion.
func (c *Consumidor) Ejecutar() {
	for {
		err := c.sesion()
		select {
		case <-c.parada:
			return
		default:
		}
		c.log.Warn("consumidor de ms07.eventos detenido; nuevo intento", "error", err, "espera", c.cfg.Reconexion)
		select {
		case <-c.parada:
			return
		case <-time.After(c.cfg.Reconexion):
		}
	}
}

// sesion conecta, consume y vuelve cuando se cierra la conexión o se detiene.
func (c *Consumidor) sesion() error {
	conexion, err := amqp.DialConfig(c.cfg.URL, amqp.Config{Heartbeat: 10 * time.Second,
		Properties: amqp.Table{"connection_name": "ms07-consumidor"}})
	if err != nil {
		// La URL lleva la contraseña: no se incluye.
		return errors.New("no se pudo conectar a inf02")
	}
	defer func() { _ = conexion.Close() }()
	canal, err := conexion.Channel()
	if err != nil {
		return err
	}
	if err := canal.Qos(c.cfg.Prefetch, 0, false); err != nil {
		return err
	}
	entregas, err := canal.Consume(ColaConsumo, "ms07", false, false, false, false, nil)
	if err != nil {
		return err
	}
	c.log.Info("consumiendo ms07.eventos")
	cerrada := conexion.NotifyClose(make(chan *amqp.Error, 1))
	fin := make(chan struct{})
	go func() {
		select {
		case <-c.parada:
			_ = conexion.Close() // cierra entregas y termina Atender
		case <-fin:
		}
	}()
	c.Atender(entregas)
	close(fin)
	if e := <-cerrada; e != nil {
		return e
	}
	return errors.New("se cerró la conexión con inf02")
}

// Acuse es la parte de una entrega AMQP que confirma o rechaza (para las pruebas).
type Acuse interface {
	Ack(multiple bool) error
	Nack(multiple, requeue bool) error
}

// Atender procesa las entregas hasta que se cierre el canal.
func (c *Consumidor) Atender(entregas <-chan amqp.Delivery) {
	for e := range entregas {
		c.Procesar(e.Body, e.MessageId, e)
	}
}

// Procesar aplica el evento y lo confirma. Uno inválido va directo a la DLQ (nack
// sin reencolar); si db01 falla se reintenta con espera creciente y luego también
// va a la DLQ. Al apagar se devuelve a la cola.
func (c *Consumidor) Procesar(cuerpo []byte, id string, acuse Acuse) {
	espera := c.cfg.Espera
	var err error
	for intento := 1; ; intento++ {
		ctx, cancelar := context.WithTimeout(context.Background(), 10*time.Second)
		err = c.manejar(ctx, cuerpo)
		cancelar()
		if err == nil {
			_ = acuse.Ack(false)
			return
		}
		if errors.Is(err, ErrInvalido) {
			c.log.Warn("evento descartado a la DLQ", "message_id", id, "error", err)
			_ = acuse.Nack(false, false)
			return
		}
		if intento >= c.cfg.Intentos {
			break
		}
		c.log.Warn("no se pudo aplicar el evento; se reintenta", "message_id", id, "intento", intento, "error", err)
		select {
		case <-c.parada:
			_ = acuse.Nack(false, true)
			return
		case <-time.After(espera):
		}
		espera *= 2
	}
	c.log.Error("evento enviado a la DLQ: no se pudo aplicar", "message_id", id, "error", err)
	_ = acuse.Nack(false, false)
}
