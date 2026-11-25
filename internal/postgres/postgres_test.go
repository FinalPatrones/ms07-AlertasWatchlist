package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/eventos"
)

// Las pruebas usan un PostgreSQL real (MS07_PG_PRUEBAS, una base desechable:
// se borran sus tablas). En CI es el servicio postgres de calidad.yml.
func base(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("MS07_PG_PRUEBAS")
	if url == "" {
		t.Skip("sin MS07_PG_PRUEBAS")
	}
	ctx := context.Background()
	limpio, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := limpio.Exec(ctx, "DROP TABLE IF EXISTS outbox, disparo_alerta, regla_alerta, watchlist_accion, evento_procesado, suscripcion_usuario, esquema_version CASCADE"); err != nil {
		t.Fatal(err)
	}
	limpio.Close()
	pool, err := Conectar(ctx, url, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func nuevaRegla(u uuid.UUID, ticker string, dir alertas.Direccion, umbral string, recurrente bool, creada time.Time) alertas.Regla {
	return alertas.Regla{ID: uuid.New(), UsuarioID: u, Ticker: ticker, Direccion: dir, Umbral: d(umbral),
		Recurrente: recurrente, Estado: alertas.Activa, CreadaEn: creada, ActualizadaEn: creada}
}

func TestMigrarEsIdempotente(t *testing.T) {
	pool := base(t)
	if err := Migrar(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM esquema_version").Scan(&n)
	if n != 3 {
		t.Fatal("tres migraciones (reglas, watchlist y premium)", n)
	}
	if _, err := Conectar(context.Background(), "::no es una url::", 1); err == nil {
		t.Fatal("URL inválida")
	}
}

func TestRepositorio(t *testing.T) {
	pool := base(t)
	repo := NuevoRepositorio(pool)
	ctx := context.Background()
	u := uuid.New()
	t0 := time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC)
	a := nuevaRegla(u, "AAPL", alertas.Sobre, "230.5", false, t0)
	b := nuevaRegla(u, "MSFT", alertas.Bajo, "400.1234", true, t0.Add(time.Minute))
	for _, r := range []alertas.Regla{a, b} {
		if err := repo.Crear(ctx, r, 2); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Crear(ctx, nuevaRegla(u, "TSLA", alertas.Sobre, "1", false, t0), 2); !errors.Is(err, alertas.ErrLimiteReglas) {
		t.Fatal("límite", err)
	}
	lista, err := repo.Listar(ctx, u)
	if err != nil || len(lista) != 2 || lista[0].ID != b.ID || !lista[0].Umbral.Equal(d("400.1234")) || lista[0].Disparos != 0 {
		t.Fatal(lista, err)
	}
	if otro, _ := repo.Listar(ctx, uuid.New()); len(otro) != 0 {
		t.Fatal("otro usuario")
	}
	if _, err := repo.Obtener(ctx, uuid.New(), a.ID); !errors.Is(err, alertas.ErrNoEncontrada) {
		t.Fatal(err)
	}
	tickers, _ := repo.TickersActivos(ctx)
	if len(tickers) != 2 || tickers[0] != "AAPL" {
		t.Fatal(tickers)
	}

	// Pausar y reactivar respetando el límite.
	a.Estado = alertas.Pausada
	if err := repo.Guardar(ctx, a, 2); err != nil {
		t.Fatal(err)
	}
	if err := repo.Crear(ctx, nuevaRegla(u, "TSLA", alertas.Sobre, "1", false, t0), 2); err != nil {
		t.Fatal("con una pausada hay cupo", err)
	}
	a.Estado = alertas.Activa
	if err := repo.Guardar(ctx, a, 2); !errors.Is(err, alertas.ErrLimiteReglas) {
		t.Fatal("reactivar sin cupo", err)
	}
	if err := repo.Guardar(ctx, alertas.Regla{ID: uuid.New(), UsuarioID: u}, 2); !errors.Is(err, alertas.ErrNoEncontrada) {
		t.Fatal(err)
	}
	activas, _ := repo.Activas(ctx)
	if len(activas) != 2 {
		t.Fatal(len(activas))
	}
	if err := repo.Eliminar(ctx, u, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.Eliminar(ctx, u, a.ID); !errors.Is(err, alertas.ErrNoEncontrada) {
		t.Fatal(err)
	}
}

func TestDispararYOutbox(t *testing.T) {
	pool := base(t)
	repo := NuevoRepositorio(pool)
	ctx := context.Background()
	u := uuid.New()
	t0 := time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC)
	unaVez := nuevaRegla(u, "AAPL", alertas.Sobre, "230", false, t0)
	recurrente := nuevaRegla(u, "MSFT", alertas.Bajo, "400", true, t0)
	for _, r := range []alertas.Regla{unaVez, recurrente} {
		if err := repo.Crear(ctx, r, 0); err != nil {
			t.Fatal(err)
		}
	}
	enfriamiento := 10 * time.Minute

	if res, _ := repo.Disparar(ctx, unaVez.ID, d("229.9999"), t0, enfriamiento); res.Disparada || !res.Existe {
		t.Fatal("no cumple", res)
	}
	res, err := repo.Disparar(ctx, unaVez.ID, d("230.00004"), t0, enfriamiento)
	if err != nil || !res.Disparada || res.Regla.Estado != alertas.Disparada || res.Regla.Disparos != 1 {
		t.Fatal(res, err)
	}
	if res, _ := repo.Disparar(ctx, unaVez.ID, d("240"), t0, enfriamiento); res.Disparada {
		t.Fatal("DISPARADA no se repite")
	}
	if res, _ := repo.Disparar(ctx, uuid.New(), d("1"), t0, enfriamiento); res.Existe {
		t.Fatal("inexistente")
	}

	if res, _ := repo.Disparar(ctx, recurrente.ID, d("399"), t0, enfriamiento); !res.Disparada || res.EnfriamientoHasta == nil {
		t.Fatal("recurrente", res)
	}
	if res, _ := repo.Disparar(ctx, recurrente.ID, d("398"), t0.Add(5*time.Minute), enfriamiento); res.Disparada ||
		res.EnfriamientoHasta == nil || !res.EnfriamientoHasta.Equal(t0.Add(enfriamiento)) {
		t.Fatal("en enfriamiento", res)
	}
	if res, _ := repo.Disparar(ctx, recurrente.ID, d("397"), t0.Add(11*time.Minute), enfriamiento); !res.Disparada {
		t.Fatal("tras el enfriamiento", res)
	}
	hist, err := repo.Historial(ctx, u, recurrente.ID, 10)
	if err != nil || len(hist) != 2 || !hist[0].Precio.Equal(d("397")) {
		t.Fatal(hist, err)
	}
	r, _ := repo.Obtener(ctx, u, recurrente.ID)
	if r.Disparos != 2 || r.UltimoDisparoEn == nil || !r.UltimoDisparoEn.Equal(t0.Add(11*time.Minute)) {
		t.Fatal(r)
	}

	// Disparos concurrentes de la misma regla: uno solo gana (fila bloqueada).
	carrera := nuevaRegla(u, "NVDA", alertas.Sobre, "1", false, t0)
	_ = repo.Crear(ctx, carrera, 0)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ganadas := 0
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res, err := repo.Disparar(ctx, carrera.ID, d("2"), t0, enfriamiento); err == nil && res.Disparada {
				mu.Lock()
				ganadas++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ganadas != 1 {
		t.Fatal("ganadas", ganadas)
	}

	// Outbox: 4 eventos (1 + 2 + 1).
	o := NuevoOutbox(pool)
	if n, _ := o.Pendientes(ctx); n != 4 {
		t.Fatal(n)
	}
	if _, err := o.Procesar(ctx, 10, func(context.Context, []eventos.Mensaje) error { return errors.New("inf02 caído") }); err == nil {
		t.Fatal("el error se propaga")
	}
	if n, _ := o.Pendientes(ctx); n != 4 {
		t.Fatal("siguen pendientes", n)
	}
	var recibidos []eventos.Mensaje
	n, err := o.Procesar(ctx, 3, func(_ context.Context, m []eventos.Mensaje) error { recibidos = append(recibidos, m...); return nil })
	if err != nil || n != 3 {
		t.Fatal(n, err)
	}
	// El cuerpo es el contrato E19 y su eventId es el ID del outbox (message_id en inf02).
	vioAAPL := false
	for _, m := range recibidos {
		var cuerpo map[string]any
		if err := json.Unmarshal(m.Cuerpo, &cuerpo); err != nil || cuerpo["tipo"] != "AlertaDisparada" ||
			cuerpo["eventId"] != m.ID.String() || m.Tipo != "AlertaDisparada" {
			t.Fatal(cuerpo, err)
		}
		if cuerpo["ticker"] == "AAPL" {
			vioAAPL = cuerpo["umbral"] == "230" && cuerpo["precio"] == "230" && cuerpo["recurrente"] == false
		}
	}
	if !vioAAPL {
		t.Fatal("falta el evento de AAPL con umbral 230 y precio redondeado a 4 decimales")
	}
	if n, _ := o.Procesar(ctx, 3, func(context.Context, []eventos.Mensaje) error { return nil }); n != 1 {
		t.Fatal(n)
	}
	if n, _ := o.Procesar(ctx, 3, func(context.Context, []eventos.Mensaje) error { return nil }); n != 0 {
		t.Fatal(n)
	}
}

func TestErroresDeConexion(t *testing.T) {
	pool := base(t)
	repo := NuevoRepositorio(pool)
	o := NuevoOutbox(pool)
	pool.Close()
	ctx := context.Background()
	u := uuid.New()
	if repo.Crear(ctx, nuevaRegla(u, "A", alertas.Sobre, "1", false, time.Now()), 1) == nil {
		t.Fatal("crear")
	}
	if _, err := repo.Listar(ctx, u); err == nil {
		t.Fatal("listar")
	}
	if _, err := repo.Historial(ctx, u, u, 1); err == nil {
		t.Fatal("historial")
	}
	if _, err := repo.Activas(ctx); err == nil {
		t.Fatal("activas")
	}
	if _, err := repo.TickersActivos(ctx); err == nil {
		t.Fatal("tickers")
	}
	if _, err := repo.Disparar(ctx, u, d("1"), time.Now(), time.Minute); err == nil {
		t.Fatal("disparar")
	}
	if repo.Eliminar(ctx, u, u) == nil || repo.Guardar(ctx, alertas.Regla{ID: u, UsuarioID: u}, 1) == nil {
		t.Fatal("eliminar/guardar")
	}
	if _, err := o.Procesar(ctx, 1, nil); err == nil {
		t.Fatal("outbox")
	}
	if _, err := o.Pendientes(ctx); err == nil {
		t.Fatal("pendientes")
	}
}
