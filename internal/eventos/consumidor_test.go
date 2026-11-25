package eventos

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

type acuseFalso struct {
	acks, nacks, reencolados int
}

func (a *acuseFalso) Ack(bool) error { a.acks++; return nil }
func (a *acuseFalso) Nack(_, requeue bool) error {
	if requeue {
		a.reencolados++
	} else {
		a.nacks++
	}
	return nil
}

func TestProcesarEventoConsumido(t *testing.T) {
	cfg := ConfigConsumidor{Intentos: 3, Espera: time.Millisecond}

	ok := &acuseFalso{}
	NuevoConsumidor(cfg, func(context.Context, []byte) error { return nil }, silencio).Procesar([]byte(`{}`), "1", ok)
	if ok.acks != 1 || ok.nacks != 0 {
		t.Fatalf("aplicado = ack: %+v", ok)
	}

	invalido := &acuseFalso{}
	llamadas := 0
	NuevoConsumidor(cfg, func(context.Context, []byte) error {
		llamadas++
		return fmt.Errorf("%w: sin usuarioId", ErrInvalido)
	}, silencio).Procesar([]byte(`{}`), "2", invalido)
	if invalido.nacks != 1 || llamadas != 1 {
		t.Fatalf("inválido = DLQ sin reintentos: %+v %d", invalido, llamadas)
	}

	recupera := &acuseFalso{}
	fallas := 2
	NuevoConsumidor(cfg, func(context.Context, []byte) error {
		if fallas > 0 {
			fallas--
			return errors.New("db01 caída")
		}
		return nil
	}, silencio).Procesar([]byte(`{}`), "3", recupera)
	if recupera.acks != 1 {
		t.Fatalf("se reintenta hasta aplicar: %+v", recupera)
	}

	agota := &acuseFalso{}
	NuevoConsumidor(cfg, func(context.Context, []byte) error { return errors.New("db01 caída") }, silencio).
		Procesar([]byte(`{}`), "4", agota)
	if agota.nacks != 1 || agota.acks != 0 {
		t.Fatalf("tras los intentos va a la DLQ: %+v", agota)
	}

	apagando := &acuseFalso{}
	c := NuevoConsumidor(ConfigConsumidor{Intentos: 5, Espera: time.Hour}, func(context.Context, []byte) error {
		return errors.New("db01 caída")
	}, silencio)
	c.Detener()
	c.Detener()
	c.Procesar([]byte(`{}`), "5", apagando)
	if apagando.reencolados != 1 {
		t.Fatalf("al apagar vuelve a la cola: %+v", apagando)
	}
}

func TestEjecutarSinInf02(t *testing.T) {
	c := NuevoConsumidor(ConfigConsumidor{URL: "amqp://x:y@127.0.0.1:1/", Reconexion: time.Millisecond}, nil, silencio)
	go func() { time.Sleep(30 * time.Millisecond); c.Detener() }()
	listo := make(chan struct{})
	go func() { c.Ejecutar(); close(listo) }()
	select {
	case <-listo:
	case <-time.After(5 * time.Second):
		t.Fatal("Ejecutar termina con Detener aunque inf02 no responda")
	}
	if c.cfg.Prefetch != 10 || c.cfg.Intentos != 3 {
		t.Fatalf("valores por defecto: %+v", c.cfg)
	}
}

func TestAtender(t *testing.T) {
	vistos := 0
	c := NuevoConsumidor(ConfigConsumidor{}, func(context.Context, []byte) error { vistos++; return nil }, silencio)
	entregas := make(chan amqp.Delivery, 2)
	entregas <- amqp.Delivery{Body: []byte(`{}`), Acknowledger: nil}
	close(entregas)
	defer func() {
		// amqp.Delivery sin Acknowledger devuelve error al confirmar; Atender lo ignora.
		if r := recover(); r != nil {
			t.Fatal(r)
		}
	}()
	c.Atender(entregas)
	if vistos != 1 {
		t.Fatal("Atender procesa cada entrega")
	}
}

// Con RABBIT_URL_PRUEBAS se consume de una cola ms07.eventos real (en producción
// la crea inf05; aquí la declara la prueba y la borra al terminar).
func TestConsumidorAMQPReal(t *testing.T) {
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
	if _, err := ch.QueueDeclare(ColaConsumo, true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = ch.QueueDelete(ColaConsumo, false, false, false) }()
	if _, err := ch.QueuePurge(ColaConsumo, false); err != nil {
		t.Fatal(err)
	}
	recibidos := make(chan string, 1)
	c := NuevoConsumidor(ConfigConsumidor{URL: url, Reconexion: 50 * time.Millisecond},
		func(_ context.Context, cuerpo []byte) error { recibidos <- string(cuerpo); return nil }, silencio)
	go c.Ejecutar()
	defer c.Detener()
	if err := ch.PublishWithContext(context.Background(), "", ColaConsumo, false, false,
		amqp.Publishing{ContentType: "application/json", MessageId: "m1", Body: []byte(`{"tipo":"SuscripcionActivada"}`)}); err != nil {
		t.Fatal(err)
	}
	select {
	case cuerpo := <-recibidos:
		if cuerpo != `{"tipo":"SuscripcionActivada"}` {
			t.Fatal(cuerpo)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("el consumidor no recibió el evento")
	}
}
