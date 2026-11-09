package eventos

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

var silencio = slog.New(slog.NewTextHandler(io.Discard, nil))

type outboxFalso struct {
	pendientes []Mensaje
	publicados []Mensaje
}

func (o *outboxFalso) Procesar(ctx context.Context, lote int, publicar func(context.Context, []Mensaje) error) (int, error) {
	n := min(lote, len(o.pendientes))
	if n == 0 {
		return 0, nil
	}
	if err := publicar(ctx, o.pendientes[:n]); err != nil {
		return 0, err
	}
	o.publicados = append(o.publicados, o.pendientes[:n]...)
	o.pendientes = o.pendientes[n:]
	return n, nil
}

type publicadorFalso struct{ fallas int }

func (p *publicadorFalso) Publicar(context.Context, []Mensaje) error {
	if p.fallas > 0 {
		p.fallas--
		return errors.New("inf02 caído")
	}
	return nil
}

func mensajes(n int) []Mensaje {
	out := make([]Mensaje, n)
	for i := range out {
		out[i] = Mensaje{ID: uuid.New(), Tipo: "AlertaDisparada", Cuerpo: []byte(`{}`), CreadoEn: time.Now()}
	}
	return out
}

func TestRelevo(t *testing.T) {
	o := &outboxFalso{pendientes: mensajes(5)}
	pub := &publicadorFalso{fallas: 1}
	r := NuevoRelevo(o, pub, 10*time.Millisecond, 2, silencio)
	ctx := context.Background()
	if n := r.Vuelta(ctx); n != 0 || len(o.pendientes) != 5 {
		t.Fatal("con inf02 caído no se marca nada", n)
	}
	if n := r.Vuelta(ctx); n != 5 || len(o.pendientes) != 0 {
		t.Fatal("publica en lotes hasta vaciar", n)
	}
	cctx, cancelar := context.WithCancel(ctx)
	o.pendientes = mensajes(1)
	go func() { time.Sleep(30 * time.Millisecond); cancelar() }()
	r.Correr(cctx)
	if len(o.pendientes) != 0 {
		t.Fatal("Correr publica")
	}
	if (SinPublicador{}).Publicar(ctx, nil) == nil {
		t.Fatal("sin inf02 falla")
	}
}

type canalFalso struct {
	publicados []amqp.Publishing
	claves     []string
	falla      error
	cerrado    bool
}

func (c *canalFalso) PublishWithDeferredConfirmWithContext(_ context.Context, exchange, clave string, _, _ bool,
	msg amqp.Publishing) (*amqp.DeferredConfirmation, error) {
	if c.falla != nil {
		return nil, c.falla
	}
	if exchange != Exchange {
		return nil, errors.New("exchange equivocado")
	}
	c.publicados = append(c.publicados, msg)
	c.claves = append(c.claves, clave)
	return nil, nil
}

func (c *canalFalso) Close() error { c.cerrado = true; return nil }

func TestPublicadorAMQP(t *testing.T) {
	canal := &canalFalso{}
	conexiones := 0
	conectar := func() (Canal, func() error, error) {
		conexiones++
		return canal, func() error { return nil }, nil
	}
	p := NuevoPublicadorAMQP(conectar, time.Second)
	ctx := context.Background()
	lote := mensajes(2)
	if err := p.Publicar(ctx, lote); err != nil {
		t.Fatal(err)
	}
	m := canal.publicados[0]
	if m.MessageId != lote[0].ID.String() || m.Type != "AlertaDisparada" || m.ContentType != "application/json" ||
		m.DeliveryMode != amqp.Persistent || m.AppId != "ms07" || canal.claves[0] != "AlertaDisparada" {
		t.Fatalf("%+v", m)
	}
	if err := p.Publicar(ctx, mensajes(1)); err != nil || conexiones != 1 {
		t.Fatal("reutiliza la conexión", err, conexiones)
	}
	canal.falla = errors.New("canal cerrado")
	if err := p.Publicar(ctx, mensajes(1)); err == nil || !canal.cerrado {
		t.Fatal("un fallo cierra el canal para reconectar", err)
	}
	canal.falla = nil
	if err := p.Publicar(ctx, mensajes(1)); err != nil || conexiones != 2 {
		t.Fatal("reconecta", err, conexiones)
	}
	p.Cerrar()

	sinInf02 := NuevoPublicadorAMQP(func() (Canal, func() error, error) { return nil, nil, errors.New("no") }, time.Second)
	if sinInf02.Publicar(ctx, mensajes(1)) == nil {
		t.Fatal("sin conexión falla")
	}
	if _, _, err := ConectorAMQP("amqp://x:y@127.0.0.1:1/")(); err == nil {
		t.Fatal("inf02 inexistente")
	}
}

// Con RABBIT_URL_PRUEBAS (CI y `make pruebas` con Docker) se publica en un
// RabbitMQ real con publisher confirms y se lee de una cola enlazada.
func TestPublicadorAMQPReal(t *testing.T) {
	url := os.Getenv("RABBIT_URL_PRUEBAS")
	if url == "" {
		t.Skip("sin RABBIT_URL_PRUEBAS")
	}
	conn, err := amqp.Dial(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.ExchangeDeclare(Exchange, "topic", true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	cola, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.QueueBind(cola.Name, "AlertaDisparada", Exchange, false, nil); err != nil {
		t.Fatal(err)
	}
	p := NuevoPublicadorAMQP(ConectorAMQP(url), 5*time.Second)
	defer p.Cerrar()
	lote := mensajes(3)
	if err := p.Publicar(context.Background(), lote); err != nil {
		t.Fatal(err)
	}
	for i := range lote {
		var msg amqp.Delivery
		var ok bool
		for range 50 {
			if msg, ok, err = ch.Get(cola.Name, true); ok || err != nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !ok || msg.MessageId != lote[i].ID.String() {
			t.Fatalf("mensaje %d: %v %v", i, ok, err)
		}
	}
}
