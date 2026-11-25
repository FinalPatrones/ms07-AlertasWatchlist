package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/acceso"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/api"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/catalogo"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/eventos"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/indice"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/postgres"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/ticks"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

// App es ms07 armado: el router HTTP y los procesos de fondo.
type App struct {
	Router    *gin.Engine
	servicio  *alertas.Servicio
	relevo    *eventos.Relevo
	publica   *eventos.PublicadorAMQP
	ticks     *ticks.Suscriptor
	consumo   *eventos.Consumidor
	pool      *pgxpool.Pool
	cerrables []func() error
	log       *slog.Logger
}

// Armar conecta db01 (y migra), db05, db04, inf02 y ms03 según la configuración.
func Armar(ctx context.Context, cfg Config, log *slog.Logger) (*App, error) {
	pool, err := postgres.Conectar(ctx, cfg.DatabaseURL, 8)
	if err != nil {
		return nil, err
	}
	a := &App{pool: pool, log: log}
	a.cerrables = append(a.cerrables, func() error { pool.Close(); return nil })

	var idx alertas.Indice = indice.NuevaMemoria()
	var redisState, redisCache *redis.Client
	if cfg.RedisStateURL != "" {
		opt, _ := redis.ParseURL(cfg.RedisStateURL)
		redisState = redis.NewClient(opt)
		a.cerrables = append(a.cerrables, redisState.Close)
		idx = indice.NuevoRedis(redisState)
	} else {
		log.Warn("REDIS_STATE_URL sin configurar: índice de reglas en memoria (solo una instancia)")
	}
	if cfg.RedisCacheURL != "" {
		opt, _ := redis.ParseURL(cfg.RedisCacheURL)
		redisCache = redis.NewClient(opt)
		a.cerrables = append(a.cerrables, redisCache.Close)
	} else {
		log.Warn("REDIS_CACHE_URL sin configurar: no llegan ticks y las reglas no se evalúan")
	}
	var cat alertas.Catalogo
	if cfg.MS03URL != "" {
		cat = catalogo.NuevoMS03(cfg.MS03URL, 3*time.Second)
	}

	repo := postgres.NuevoRepositorio(pool).ConMaxActivas(cfg.Alertas.MaxActivasPorUsuario)
	var avisar func()
	a.servicio = alertas.NuevoServicio(repo, idx, cat, cfg.Alertas, alertas.ConLogger(log),
		alertas.ConSuscripciones(repo),
		alertas.ConAvisoCambios(func() {
			if avisar != nil {
				avisar()
			}
		}))
	if redisCache != nil {
		a.ticks = ticks.NuevoSuscriptor(redisCache, a.servicio, a.servicio.TickersActivos, cfg.IntervaloTickers, log)
		avisar = a.ticks.Avisar
	}

	var pub eventos.Publicador = eventos.SinPublicador{}
	if cfg.RabbitURL != "" {
		a.publica = eventos.NuevoPublicadorAMQP(eventos.ConectorAMQP(cfg.RabbitURL), 5*time.Second)
		pub = a.publica
		a.consumo = eventos.NuevoConsumidor(eventos.ConfigConsumidor{URL: cfg.RabbitURL}, ManejadorSuscripciones(a.servicio), log)
	} else {
		log.Warn("RABBITMQ_URL_SOPORTE sin configurar: AlertaDisparada queda en el outbox")
	}
	outbox := postgres.NuevoOutbox(pool)
	a.relevo = eventos.NuevoRelevo(outbox, pub, cfg.IntervaloOutbox, 50, log)

	politica := acceso.PoliticaPara(cfg.SoloPremium)
	log.Info("política de acceso a las alertas", "politica", politica.Nombre())

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	chequeos := []chequeo{
		{"db01", func(ctx context.Context) error { return pool.Ping(ctx) }, true},
		{"db05", pingRedis(redisState), false},
		{"db04", pingRedis(redisCache), false},
		{"inf02", nil, false},
	}
	if cfg.RabbitURL != "" {
		chequeos[3].revisar = func(ctx context.Context) error {
			n, err := outbox.Pendientes(ctx)
			if err != nil {
				return err
			}
			if n > 100 {
				return fmt.Errorf("%d eventos sin publicar en el outbox", n)
			}
			return nil
		}
	}
	r.GET("/salud", a.salud(chequeos, cfg.TiempoChequeo, politica.Nombre()))
	api.Registrar(r, a.servicio, politica, log)
	var catMS02 watchlist.Catalogo
	if cfg.MS02URL != "" {
		catMS02 = catalogo.NuevoMS02(cfg.MS02URL, 3*time.Second)
	} else {
		log.Warn("MS02_URL=no: la watchlist no valida que la acción esté habilitada en ms02")
	}
	api.RegistrarWatchlist(r, watchlist.NuevoServicio(postgres.NuevaWatchlist(pool), catMS02, cfg.WatchlistMax), politica, log)
	if err := api.RegistrarDocs(r); err != nil {
		a.Cerrar()
		return nil, err
	}
	a.Router = r
	return a, nil
}

// Correr reconstruye el índice desde db01 y lanza el suscriptor de ticks y el
// relevo del outbox hasta que se cancele el contexto.
func (a *App) Correr(ctx context.Context) {
	if res, err := a.servicio.Reindexar(ctx); err != nil {
		a.log.Error("no se pudo reconstruir el índice al arrancar", "error", err)
	} else {
		a.log.Info("índice de alertas reconstruido", "reglas", res.Reglas, "tickers", res.Tickers)
	}
	var wg sync.WaitGroup
	if a.ticks != nil {
		wg.Add(1)
		go func() { defer wg.Done(); a.ticks.Correr(ctx) }()
	}
	if a.consumo != nil {
		go func() { <-ctx.Done(); a.consumo.Detener() }()
		wg.Add(1)
		go func() { defer wg.Done(); a.consumo.Ejecutar() }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); a.relevo.Correr(ctx) }()
	wg.Wait()
}

// Cerrar libera las conexiones.
func (a *App) Cerrar() {
	if a.consumo != nil {
		a.consumo.Detener()
	}
	if a.publica != nil {
		a.publica.Cerrar()
	}
	for i := len(a.cerrables) - 1; i >= 0; i-- {
		_ = a.cerrables[i]()
	}
}

type chequeo struct {
	nombre string
	// revisar nil = sin configurar.
	revisar func(context.Context) error
	// critico: si falla, /salud responde 503.
	critico bool
}

func pingRedis(c *redis.Client) func(context.Context) error {
	if c == nil {
		return nil
	}
	return func(ctx context.Context) error { return c.Ping(ctx).Err() }
}

// SaludJSON es la respuesta de /salud.
type SaludJSON struct {
	Servicio     string            `json:"servicio"`
	Estado       string            `json:"estado"`
	Politica     string            `json:"politica"`
	Tickers      []string          `json:"tickers"`
	Dependencias map[string]string `json:"dependencias"`
}

func (a *App) salud(chequeos []chequeo, plazo time.Duration, politica string) gin.HandlerFunc {
	return func(c *gin.Context) {
		out := SaludJSON{Servicio: "ms07", Estado: "ok", Politica: politica, Tickers: []string{},
			Dependencias: map[string]string{}}
		if a.ticks != nil {
			out.Tickers = a.ticks.Tickers()
		}
		codigo := http.StatusOK
		for _, ch := range chequeos {
			if ch.revisar == nil {
				out.Dependencias[ch.nombre] = "sin_configurar"
				continue
			}
			ctx, cancelar := context.WithTimeout(c.Request.Context(), plazo)
			err := ch.revisar(ctx)
			cancelar()
			if err == nil {
				out.Dependencias[ch.nombre] = "ok"
				continue
			}
			out.Dependencias[ch.nombre] = "error"
			out.Estado = "degradado"
			if ch.critico {
				codigo = http.StatusServiceUnavailable
			}
			if !errors.Is(err, context.Canceled) {
				a.log.Warn("dependencia con error en /salud", "dependencia", ch.nombre, "error", err)
			}
		}
		c.JSON(codigo, out)
	}
}

// ManejadorSuscripciones aplica SuscripcionActivada y SuscripcionCancelada de ms11
// (cola ms07.eventos): pausa las reglas de quien deja de ser premium y reanuda las
// que pausó el sistema cuando vuelve a serlo. Otros tipos se confirman sin más.
func ManejadorSuscripciones(s *alertas.Servicio) eventos.Manejador {
	return func(ctx context.Context, cuerpo []byte) error {
		ev, ok, err := alertas.ParsearEventoSuscripcion(cuerpo)
		if err != nil {
			return fmt.Errorf("%w: %w", eventos.ErrInvalido, err)
		}
		if !ok {
			return nil
		}
		_, err = s.ProcesarSuscripcion(ctx, ev)
		return err
	}
}
