// Package app lee la configuración de ms07 y arma el servicio.
package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

// MS03PorDefecto es ms03 dentro de la red backend.
const MS03PorDefecto = "http://ms03:8080"

// MS02PorDefecto es ms02 dentro de la red backend (catálogo de acciones).
const MS02PorDefecto = "http://ms02:8000"

// Config de ms07. Las URL de db01, db04, db05 e inf02 (con sus claves) llegan en
// ms07.datos.env, que escribe el rol bases_datos de inf05. Lo demás tiene valores
// por defecto y se cambia en Infisical prod /ms07 (llega en ms07.env).
type Config struct {
	Puerto string
	// DatabaseURL es db01, base bd_alertas (obligatoria).
	DatabaseURL string
	// RedisStateURL es db05: índice de reglas. Vacía = índice en memoria (una instancia).
	RedisStateURL string
	// RedisCacheURL es db04: ticks.{ticker} de ms03. Vacía = no se evalúan reglas.
	RedisCacheURL string
	// RabbitURL es inf02, vhost /soporte. Vacía = los eventos esperan en el outbox.
	RabbitURL string
	// MS03URL valida que el ticker exista. Vacía = no se valida.
	MS03URL string
	// MS02URL confirma que la acción de la watchlist esté habilitada. Vacía = no se valida.
	MS02URL string
	// WatchlistMax es el tope de acciones por usuario (WATCHLIST_MAX).
	WatchlistMax int
	// SoloPremium activa la política SoloPremium (ALERTAS_SOLO_PREMIUM).
	SoloPremium bool
	Alertas     alertas.Config
	// IntervaloOutbox, IntervaloTickers: cada cuánto se publica el outbox y se
	// resincronizan las suscripciones de ticks.
	IntervaloOutbox  time.Duration
	IntervaloTickers time.Duration
	TiempoChequeo    time.Duration
}

// ConfigDesdeEntorno lee las variables, valida su formato y no se conecta.
func ConfigDesdeEntorno(getenv func(string) string) (Config, error) {
	valor := func(clave, porDefecto string) string {
		if v := strings.TrimSpace(getenv(clave)); v != "" {
			return v
		}
		return porDefecto
	}
	cfg := Config{
		Puerto:           valor("PUERTO", "8080"),
		DatabaseURL:      valor("DATABASE_URL", ""),
		RedisStateURL:    valor("REDIS_STATE_URL", ""),
		RedisCacheURL:    valor("REDIS_CACHE_URL", ""),
		RabbitURL:        valor("RABBITMQ_URL_SOPORTE", ""),
		MS03URL:          valor("MS03_URL", MS03PorDefecto),
		MS02URL:          valor("MS02_URL", MS02PorDefecto),
		Alertas:          alertas.ConfigPorDefecto(),
		IntervaloOutbox:  time.Second,
		IntervaloTickers: 30 * time.Second,
		TiempoChequeo:    2 * time.Second,
	}
	if strings.EqualFold(cfg.MS03URL, "no") {
		cfg.MS03URL = ""
	}
	if strings.EqualFold(cfg.MS02URL, "no") {
		cfg.MS02URL = ""
	}
	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("falta DATABASE_URL (db01, bd_alertas): llega en ms07.datos.env")
	}
	var err error
	if cfg.SoloPremium, err = booleano(valor("ALERTAS_SOLO_PREMIUM", "false")); err != nil {
		return cfg, fmt.Errorf("ALERTAS_SOLO_PREMIUM: %w", err)
	}
	if v := valor("ALERTAS_MAX_ACTIVAS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			return cfg, fmt.Errorf("ALERTAS_MAX_ACTIVAS: entero de 1 a 1000, llegó %q", v)
		}
		cfg.Alertas.MaxActivasPorUsuario = n
	}
	if v := valor("WATCHLIST_MAX", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			return cfg, fmt.Errorf("WATCHLIST_MAX: entero de 1 a 500, llegó %q", v)
		}
		cfg.WatchlistMax = n
	}
	duraciones := []struct {
		clave   string
		destino *time.Duration
	}{
		{"ALERTAS_ENFRIAMIENTO", &cfg.Alertas.Enfriamiento},
		{"OUTBOX_INTERVALO", &cfg.IntervaloOutbox},
		{"TICKS_RESINCRONIZAR", &cfg.IntervaloTickers},
		{"SALUD_TIEMPO_CHEQUEO", &cfg.TiempoChequeo},
	}
	for _, d := range duraciones {
		if v := valor(d.clave, ""); v != "" {
			dur, err := time.ParseDuration(v)
			if err != nil || dur <= 0 {
				return cfg, fmt.Errorf("%s: duración inválida %q (use p. ej. 15m)", d.clave, v)
			}
			*d.destino = dur
		}
	}
	for clave, u := range map[string]string{"REDIS_STATE_URL": cfg.RedisStateURL, "REDIS_CACHE_URL": cfg.RedisCacheURL} {
		if u == "" {
			continue
		}
		if _, err := redis.ParseURL(u); err != nil {
			// Sin la URL en el error: lleva la clave de Redis.
			return cfg, fmt.Errorf("%s no es una URL de Redis válida", clave)
		}
	}
	return cfg, nil
}

func booleano(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "true", "1", "si", "sí":
		return true, nil
	case "false", "0", "no":
		return false, nil
	}
	return false, fmt.Errorf("se esperaba true o false, llegó %q", v)
}
