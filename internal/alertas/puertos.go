package alertas

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Repositorio es la fuente de verdad (db01, bd_alertas).
type Repositorio interface {
	// Crear guarda la regla si el usuario tiene menos de maxActivas reglas activas;
	// si no, devuelve ErrLimiteReglas.
	Crear(ctx context.Context, r Regla, maxActivas int) error
	// Listar devuelve las reglas del usuario, las más recientes primero.
	Listar(ctx context.Context, usuarioID uuid.UUID) ([]Regla, error)
	// Obtener devuelve la regla si es del usuario; si no, ErrNoEncontrada.
	Obtener(ctx context.Context, usuarioID, id uuid.UUID) (Regla, error)
	// Guardar actualiza dirección, umbral, recurrente y estado. Si la regla pasa a
	// ACTIVA desde otro estado, respeta el límite de maxActivas.
	Guardar(ctx context.Context, r Regla, maxActivas int) error
	// Eliminar borra la regla del usuario (y su historial); ErrNoEncontrada si no existe.
	Eliminar(ctx context.Context, usuarioID, id uuid.UUID) error
	// Historial devuelve los disparos de la regla, los más recientes primero.
	Historial(ctx context.Context, usuarioID, id uuid.UUID, limite int) ([]Disparo, error)
	// Activas devuelve todas las reglas ACTIVA (para reconstruir el índice).
	Activas(ctx context.Context) ([]Regla, error)
	// TickersActivos devuelve los tickers con al menos una regla ACTIVA.
	TickersActivos(ctx context.Context) ([]string, error)
	// Disparar registra el disparo de la regla en una transacción: comprueba con la
	// fila bloqueada que siga ACTIVA, que el precio la cumpla y que haya pasado el
	// enfriamiento desde el último disparo; inserta el disparo, deja la regla en
	// DISPARADA si no es recurrente y escribe AlertaDisparada en el outbox.
	Disparar(ctx context.Context, id uuid.UUID, precio decimal.Decimal, en time.Time, enfriamiento time.Duration) (ResultadoDisparo, error)
}

// ResultadoDisparo dice qué pasó en Repositorio.Disparar.
type ResultadoDisparo struct {
	// Disparada: se registró el disparo y el evento.
	Disparada bool
	// Regla es la regla después del intento; Existe es false si ya no existe.
	Regla  Regla
	Existe bool
	// EnfriamientoHasta: si es recurrente y está en enfriamiento, hasta cuándo.
	EnfriamientoHasta *time.Time
}

// Indice acelera la evaluación por tick (db05: ZSET por ticker y dirección con
// el umbral como score). Se reconstruye desde el Repositorio.
type Indice interface {
	Agregar(ctx context.Context, r Regla) error
	Quitar(ctx context.Context, r Regla) error
	// Candidatas devuelve los ID de las reglas que el precio podría cumplir.
	Candidatas(ctx context.Context, ticker string, precio decimal.Decimal) ([]uuid.UUID, error)
	// Reconstruir reemplaza todo el índice por estas reglas.
	Reconstruir(ctx context.Context, reglas []Regla) error
}

// Catalogo confirma que un ticker existe (ms03). Un fallo de ms03 no impide crear
// la regla: solo ErrTickerNoEncontrado la rechaza.
type Catalogo interface {
	Existe(ctx context.Context, ticker string) error
}
