// Command servidor arranca ms07 (Alertas y Watchlist).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/app"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := correr(log); err != nil {
		log.Error("ms07 se detuvo", "error", err)
		os.Exit(1)
	}
}

func correr(log *slog.Logger) error {
	cfg, err := app.ConfigDesdeEntorno(os.Getenv)
	if err != nil {
		return err
	}
	ctx, detener := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer detener()

	a, err := app.Armar(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.Cerrar()

	srv := &http.Server{Addr: ":" + cfg.Puerto, Handler: a.Router, ReadHeaderTimeout: 10 * time.Second}
	fondo := make(chan struct{})
	go func() { defer close(fondo); a.Correr(ctx) }()
	errServidor := make(chan error, 1)
	go func() { errServidor <- srv.ListenAndServe() }()
	log.Info("ms07 escuchando", "puerto", cfg.Puerto)

	select {
	case err := <-errServidor:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	apagar, cancelar := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelar()
	_ = srv.Shutdown(apagar)
	detener()
	<-fondo
	return nil
}
