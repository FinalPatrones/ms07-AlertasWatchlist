// Package eventos lleva el outbox de bd_alertas a inf02 (RabbitMQ, vhost
// /soporte, exchange acciones.eventos) con publisher confirms.
package eventos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Exchange de los eventos de negocio (catálogo, inf02).
const Exchange = "acciones.eventos"

// Mensaje es un evento del outbox.
type Mensaje struct {
	ID       uuid.UUID
	Tipo     string
	Cuerpo   []byte
	CreadoEn time.Time
}

// Pendientes es el outbox: entrega un lote y lo marca publicado si publicar no falla.
type Pendientes interface {
	Procesar(ctx context.Context, lote int, publicar func(context.Context, []Mensaje) error) (int, error)
}

// Publicador entrega un lote a inf02 y devuelve error si alguno no se confirmó.
type Publicador interface {
	Publicar(ctx context.Context, mensajes []Mensaje) error
}

// Relevo revisa el outbox cada intervalo y publica lo pendiente.
type Relevo struct {
	pendientes Pendientes
	publicador Publicador
	intervalo  time.Duration
	lote       int
	log        *slog.Logger
}

// NuevoRelevo crea el relevo.
func NuevoRelevo(p Pendientes, pub Publicador, intervalo time.Duration, lote int, log *slog.Logger) *Relevo {
	return &Relevo{pendientes: p, publicador: pub, intervalo: intervalo, lote: lote, log: log}
}

// Correr publica hasta que se cancele el contexto. Si inf02 falla, los eventos
// siguen en db01 y se reintentan en la siguiente vuelta.
func (r *Relevo) Correr(ctx context.Context) {
	t := time.NewTicker(r.intervalo)
	defer t.Stop()
	for {
		r.Vuelta(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Vuelta publica lotes hasta vaciar el outbox o fallar; devuelve cuántos publicó.
func (r *Relevo) Vuelta(ctx context.Context) int {
	total := 0
	for ctx.Err() == nil {
		n, err := r.pendientes.Procesar(ctx, r.lote, r.publicador.Publicar)
		if err != nil {
			r.log.Warn("outbox: inf02 no confirmó; se reintenta en la siguiente vuelta", "error", err)
			return total
		}
		total += n
		if n < r.lote {
			return total
		}
	}
	return total
}

// Canal es lo que el publicador usa de un canal AMQP (amqp091 lo cumple).
type Canal interface {
	PublishWithDeferredConfirmWithContext(ctx context.Context, exchange, clave string, mandatory, immediate bool,
		msg amqp.Publishing) (*amqp.DeferredConfirmation, error)
	Close() error
}

// Conector abre una conexión y un canal en modo confirm.
type Conector func() (Canal, func() error, error)

// ConectorAMQP conecta a la URL de inf02 (RABBITMQ_URL_SOPORTE).
func ConectorAMQP(url string) Conector {
	return func() (Canal, func() error, error) {
		conn, err := amqp.DialConfig(url, amqp.Config{Heartbeat: 10 * time.Second, Properties: amqp.Table{"connection_name": "ms07"}})
		if err != nil {
			// La URL lleva la contraseña: no se incluye.
			return nil, nil, errors.New("no se pudo conectar a inf02")
		}
		ch, err := conn.Channel()
		if err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("abrir canal en inf02: %w", err)
		}
		if err := ch.Confirm(false); err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("activar publisher confirms: %w", err)
		}
		return ch, conn.Close, nil
	}
}

// PublicadorAMQP publica en acciones.eventos con la clave igual al tipo, igual
// que los demás publicadores (ms01): message_id = eventId del outbox, type,
// content_type JSON, persistente y app_id ms07.
type PublicadorAMQP struct {
	conectar Conector
	espera   time.Duration

	mu     sync.Mutex
	canal  Canal
	cerrar func() error
}

// NuevoPublicadorAMQP crea el publicador; se conecta en la primera publicación.
func NuevoPublicadorAMQP(conectar Conector, espera time.Duration) *PublicadorAMQP {
	return &PublicadorAMQP{conectar: conectar, espera: espera}
}

// Publicar implementa Publicador.
func (p *PublicadorAMQP) Publicar(ctx context.Context, mensajes []Mensaje) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.canal == nil {
		canal, cerrar, err := p.conectar()
		if err != nil {
			return err
		}
		p.canal, p.cerrar = canal, cerrar
	}
	ctx, cancelar := context.WithTimeout(ctx, p.espera)
	defer cancelar()
	confirmaciones := make([]*amqp.DeferredConfirmation, 0, len(mensajes))
	for _, m := range mensajes {
		dc, err := p.canal.PublishWithDeferredConfirmWithContext(ctx, Exchange, m.Tipo, false, false, amqp.Publishing{
			ContentType:     "application/json",
			ContentEncoding: "utf-8",
			DeliveryMode:    amqp.Persistent,
			MessageId:       m.ID.String(),
			Type:            m.Tipo,
			Timestamp:       m.CreadoEn,
			AppId:           "ms07",
			Body:            m.Cuerpo,
		})
		if err != nil {
			p.reiniciar()
			return fmt.Errorf("publicar %s %s: %w", m.Tipo, m.ID, err)
		}
		confirmaciones = append(confirmaciones, dc)
	}
	for i, dc := range confirmaciones {
		if dc == nil {
			continue
		}
		ack, err := dc.WaitContext(ctx)
		if err != nil {
			p.reiniciar()
			return fmt.Errorf("esperar la confirmación de %s: %w", mensajes[i].ID, err)
		}
		if !ack {
			return fmt.Errorf("inf02 rechazó (nack) %s", mensajes[i].ID)
		}
	}
	return nil
}

// Cerrar cierra la conexión.
func (p *PublicadorAMQP) Cerrar() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reiniciar()
}

func (p *PublicadorAMQP) reiniciar() {
	if p.canal != nil {
		_ = p.canal.Close()
	}
	if p.cerrar != nil {
		_ = p.cerrar()
	}
	p.canal, p.cerrar = nil, nil
}

// SinPublicador no tiene inf02: los eventos se quedan en el outbox.
type SinPublicador struct{}

// Publicar implementa Publicador.
func (SinPublicador) Publicar(context.Context, []Mensaje) error {
	return errors.New("RABBITMQ_URL_SOPORTE sin configurar")
}
