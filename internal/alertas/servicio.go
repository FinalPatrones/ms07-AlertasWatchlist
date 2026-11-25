package alertas

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Config del servicio de alertas.
type Config struct {
	// MaxActivasPorUsuario limita las reglas ACTIVA de cada usuario.
	MaxActivasPorUsuario int
	// Enfriamiento entre dos disparos de una regla recurrente.
	Enfriamiento time.Duration
	// LimiteHistorial es el máximo de disparos que devuelve Historial.
	LimiteHistorial int
}

// ConfigPorDefecto: 50 reglas activas, 15 min de enfriamiento y 100 disparos.
func ConfigPorDefecto() Config {
	return Config{MaxActivasPorUsuario: 50, Enfriamiento: 15 * time.Minute, LimiteHistorial: 100}
}

// Servicio son los casos de uso de ms07 sobre las reglas de alerta.
type Servicio struct {
	repo     Repositorio
	indice   Indice
	catalogo Catalogo
	cfg      Config
	log      *slog.Logger
	ahora    func() time.Time
	// alCambiar avisa que cambió el conjunto de tickers con reglas activas
	// (el suscriptor de ticks se resincroniza). Nunca bloquea.
	alCambiar func()
	// suscripciones aplica los eventos de ms11 (nil = no se consumen).
	suscripciones RepositorioSuscripciones

	// enfriando evita ir a db01 en cada tick mientras una regla recurrente está en
	// enfriamiento. Es solo un atajo: db01 decide (Disparar).
	mu        sync.Mutex
	enfriando map[uuid.UUID]time.Time
}

// Opcion configura el Servicio.
type Opcion func(*Servicio)

// ConReloj cambia la hora (pruebas).
func ConReloj(f func() time.Time) Opcion { return func(s *Servicio) { s.ahora = f } }

// ConAvisoCambios registra quién recibe el aviso de cambios en los tickers.
func ConAvisoCambios(f func()) Opcion { return func(s *Servicio) { s.alCambiar = f } }

// ConLogger cambia el logger.
func ConLogger(l *slog.Logger) Opcion { return func(s *Servicio) { s.log = l } }

// NuevoServicio arma el servicio. catalogo puede ser nil (no se valida el ticker).
func NuevoServicio(repo Repositorio, indice Indice, catalogo Catalogo, cfg Config, opciones ...Opcion) *Servicio {
	s := &Servicio{
		repo: repo, indice: indice, catalogo: catalogo, cfg: cfg,
		log: slog.Default(), ahora: time.Now, alCambiar: func() {},
		enfriando: map[uuid.UUID]time.Time{},
	}
	for _, o := range opciones {
		o(s)
	}
	return s
}

// Config devuelve la configuración vigente.
func (s *Servicio) Config() Config { return s.cfg }

// Crear valida y guarda una regla ACTIVA del usuario y la agrega al índice.
func (s *Servicio) Crear(ctx context.Context, usuarioID uuid.UUID, n NuevaRegla) (Regla, error) {
	ticker, err := NormalizarTicker(n.Ticker)
	if err != nil {
		return Regla{}, err
	}
	direccion, err := ValidarDireccion(string(n.Direccion))
	if err != nil {
		return Regla{}, err
	}
	if err := ValidarUmbral(n.Umbral); err != nil {
		return Regla{}, err
	}
	if s.catalogo != nil {
		if err := s.catalogo.Existe(ctx, ticker); err != nil {
			if errors.Is(err, ErrTickerNoEncontrado) {
				return Regla{}, err
			}
			// ms03 no responde: se acepta la regla (el ticker ya tiene formato válido).
			s.log.Warn("no se pudo confirmar el ticker con ms03; se acepta la regla", "ticker", ticker, "error", err)
		}
	}
	ahora := s.ahora().UTC()
	r := Regla{
		ID: uuid.New(), UsuarioID: usuarioID, Ticker: ticker, Direccion: direccion,
		Umbral: n.Umbral, Recurrente: n.Recurrente, Estado: Activa,
		CreadaEn: ahora, ActualizadaEn: ahora,
	}
	if err := s.repo.Crear(ctx, r, s.cfg.MaxActivasPorUsuario); err != nil {
		return Regla{}, err
	}
	s.reindexar(ctx, r, nil)
	return r, nil
}

// Listar devuelve las reglas del usuario.
func (s *Servicio) Listar(ctx context.Context, usuarioID uuid.UUID) ([]Regla, error) {
	return s.repo.Listar(ctx, usuarioID)
}

// Actualizar aplica los cambios a una regla del usuario y ajusta el índice.
func (s *Servicio) Actualizar(ctx context.Context, usuarioID, id uuid.UUID, c CambiosRegla) (Regla, error) {
	if c.Vacio() {
		return Regla{}, invalido("no hay cambios: envíe direccion, umbral, recurrente o estado")
	}
	antes, err := s.repo.Obtener(ctx, usuarioID, id)
	if err != nil {
		return Regla{}, err
	}
	despues, err := antes.Aplicar(c)
	if err != nil {
		return Regla{}, err
	}
	despues.ActualizadaEn = s.ahora().UTC()
	if err := s.repo.Guardar(ctx, despues, s.cfg.MaxActivasPorUsuario); err != nil {
		return Regla{}, err
	}
	s.olvidarEnfriamiento(id)
	s.reindexar(ctx, despues, &antes)
	return despues, nil
}

// Eliminar borra la regla del usuario y la quita del índice.
func (s *Servicio) Eliminar(ctx context.Context, usuarioID, id uuid.UUID) error {
	r, err := s.repo.Obtener(ctx, usuarioID, id)
	if err != nil {
		return err
	}
	if err := s.repo.Eliminar(ctx, usuarioID, id); err != nil {
		return err
	}
	s.olvidarEnfriamiento(id)
	if err := s.indice.Quitar(ctx, r); err != nil {
		s.log.Warn("no se pudo quitar la regla del índice (se corrige al reindexar)", "regla", id, "error", err)
	}
	s.alCambiar()
	return nil
}

// Historial devuelve los disparos de una regla del usuario.
func (s *Servicio) Historial(ctx context.Context, usuarioID, id uuid.UUID) ([]Disparo, error) {
	if _, err := s.repo.Obtener(ctx, usuarioID, id); err != nil {
		return nil, err
	}
	return s.repo.Historial(ctx, usuarioID, id, s.cfg.LimiteHistorial)
}

// ResultadoReindexar resume POST /admin/alertas/reindexar.
type ResultadoReindexar struct {
	Reglas  int
	Tickers int
}

// Reindexar reconstruye el índice de db05 desde db01.
func (s *Servicio) Reindexar(ctx context.Context) (ResultadoReindexar, error) {
	reglas, err := s.repo.Activas(ctx)
	if err != nil {
		return ResultadoReindexar{}, err
	}
	if err := s.indice.Reconstruir(ctx, reglas); err != nil {
		return ResultadoReindexar{}, err
	}
	tickers := map[string]struct{}{}
	for _, r := range reglas {
		tickers[r.Ticker] = struct{}{}
	}
	s.alCambiar()
	return ResultadoReindexar{Reglas: len(reglas), Tickers: len(tickers)}, nil
}

// TickersActivos devuelve los tickers que hay que escuchar.
func (s *Servicio) TickersActivos(ctx context.Context) ([]string, error) {
	return s.repo.TickersActivos(ctx)
}

// ProcesarTick evalúa las reglas del ticker con el precio del tick y devuelve
// cuántas se dispararon. Las candidatas salen del índice; db01 confirma cada una.
func (s *Servicio) ProcesarTick(ctx context.Context, ticker string, precio decimal.Decimal) (int, error) {
	if !precio.IsPositive() {
		return 0, nil
	}
	ids, err := s.indice.Candidatas(ctx, ticker, precio)
	if err != nil {
		return 0, fmt.Errorf("consultar el índice de %s: %w", ticker, err)
	}
	ahora := s.ahora().UTC()
	disparadas := 0
	for _, id := range ids {
		if s.enEnfriamiento(id, ahora) {
			continue
		}
		res, err := s.repo.Disparar(ctx, id, precio, ahora, s.cfg.Enfriamiento)
		if err != nil {
			s.log.Error("no se pudo registrar el disparo", "regla", id, "ticker", ticker, "error", err)
			continue
		}
		s.despuesDeDisparar(ctx, id, res)
		if res.Disparada {
			disparadas++
			s.log.Info("alerta disparada", "regla", id, "ticker", ticker, "precio", precio.String())
		}
	}
	return disparadas, nil
}

func (s *Servicio) despuesDeDisparar(ctx context.Context, id uuid.UUID, res ResultadoDisparo) {
	switch {
	case !res.Existe:
		// Borrada en db01 pero aún en el índice: se limpia.
		if err := s.indice.Quitar(ctx, Regla{ID: id}); err != nil {
			s.log.Warn("no se pudo quitar una regla borrada del índice", "regla", id, "error", err)
		}
	case !res.Regla.EnIndice():
		if err := s.indice.Quitar(ctx, res.Regla); err != nil {
			s.log.Warn("no se pudo quitar la regla del índice", "regla", id, "error", err)
		}
		s.alCambiar()
	case res.EnfriamientoHasta != nil:
		s.mu.Lock()
		s.enfriando[id] = *res.EnfriamientoHasta
		s.mu.Unlock()
	}
}

func (s *Servicio) enEnfriamiento(id uuid.UUID, ahora time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	hasta, ok := s.enfriando[id]
	if !ok {
		return false
	}
	if ahora.Before(hasta) {
		return true
	}
	delete(s.enfriando, id)
	return false
}

func (s *Servicio) olvidarEnfriamiento(id uuid.UUID) {
	s.mu.Lock()
	delete(s.enfriando, id)
	s.mu.Unlock()
}

// reindexar deja la regla en el índice según su estado. db01 ya está guardado:
// un fallo del índice solo se registra (POST /admin/alertas/reindexar lo corrige).
func (s *Servicio) reindexar(ctx context.Context, r Regla, antes *Regla) {
	if antes != nil {
		if err := s.indice.Quitar(ctx, *antes); err != nil {
			s.log.Warn("no se pudo quitar la versión anterior del índice", "regla", r.ID, "error", err)
		}
	}
	if r.EnIndice() {
		if err := s.indice.Agregar(ctx, r); err != nil {
			s.log.Warn("no se pudo agregar la regla al índice", "regla", r.ID, "error", err)
		}
	}
	s.alCambiar()
}
