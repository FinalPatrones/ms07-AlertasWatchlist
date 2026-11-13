package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/acceso"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/watchlist"
)

// CasosWatchlist son los casos de uso de la watchlist que usa la API.
type CasosWatchlist interface {
	Listar(ctx context.Context, usuarioID uuid.UUID) ([]watchlist.Item, error)
	Agregar(ctx context.Context, usuarioID uuid.UUID, ticker string) (watchlist.Item, bool, error)
	Quitar(ctx context.Context, usuarioID uuid.UUID, ticker string) (bool, error)
	Maximo() int
}

// ItemWatchlistJSON es una acción de la lista. Los ejemplos son ficticios.
type ItemWatchlistJSON struct {
	Ticker     string    `json:"ticker" example:"AAPL"`
	AgregadaEn time.Time `json:"agregadaEn" example:"2026-11-12T14:00:00Z"`
}

// WatchlistJSON es la respuesta de GET /watchlist.
type WatchlistJSON struct {
	Acciones []ItemWatchlistJSON `json:"acciones"`
	Maximo   int                 `json:"maximo" example:"50" description:"Acciones permitidas en la lista."`
}

// RegistrarWatchlist agrega GET /watchlist y POST|DELETE /watchlist/{ticker}. Usa
// la misma Politica que las alertas: con ALERTAS_SOLO_PREMIUM=true solo entran
// los premium (403 premium_requerido).
func RegistrarWatchlist(r gin.IRouter, w CasosWatchlist, politica acceso.Politica, log *slog.Logger) {
	h := &manejadorWatchlist{w: w, base: &manejador{politica: politica, log: log}}
	g := r.Group("/watchlist", h.base.identidad, h.permitir)
	g.GET("", h.listar)
	g.POST("/:ticker", h.agregar)
	g.DELETE("/:ticker", h.quitar)
}

type manejadorWatchlist struct {
	w    CasosWatchlist
	base *manejador
}

func (h *manejadorWatchlist) permitir(c *gin.Context) {
	if err := h.base.politica.Permitir(usuario(c)); err != nil {
		if errors.Is(err, acceso.ErrPremiumRequerido) {
			responderError(c, http.StatusForbidden, "premium_requerido", "La watchlist es parte del plan Premium.")
			return
		}
		responderError(c, http.StatusForbidden, "sin_permiso", "No puede usar la watchlist.")
		return
	}
	c.Next()
}

func itemJSON(it watchlist.Item) ItemWatchlistJSON {
	return ItemWatchlistJSON{Ticker: it.Ticker, AgregadaEn: it.AgregadaEn.UTC()}
}

func (h *manejadorWatchlist) listar(c *gin.Context) {
	items, err := h.w.Listar(c.Request.Context(), usuario(c).UsuarioID)
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	out := WatchlistJSON{Acciones: make([]ItemWatchlistJSON, 0, len(items)), Maximo: h.w.Maximo()}
	for _, it := range items {
		out.Acciones = append(out.Acciones, itemJSON(it))
	}
	c.JSON(http.StatusOK, out)
}

func (h *manejadorWatchlist) agregar(c *gin.Context) {
	it, creado, err := h.w.Agregar(c.Request.Context(), usuario(c).UsuarioID, c.Param("ticker"))
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	if !creado {
		c.JSON(http.StatusOK, itemJSON(it))
		return
	}
	c.Header("Location", "/watchlist/"+it.Ticker)
	c.JSON(http.StatusCreated, itemJSON(it))
}

func (h *manejadorWatchlist) quitar(c *gin.Context) {
	if _, err := h.w.Quitar(c.Request.Context(), usuario(c).UsuarioID, c.Param("ticker")); err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *manejadorWatchlist) responderErrorDominio(c *gin.Context, err error) {
	var v *alertas.ErrorValidacion
	switch {
	case errors.As(err, &v):
		responderError(c, http.StatusBadRequest, "datos_invalidos", v.Mensaje)
	case errors.Is(err, watchlist.ErrLimite):
		responderError(c, http.StatusConflict, "limite_watchlist",
			"Llegó al máximo de acciones en la watchlist: quite una antes de agregar otra.")
	case errors.Is(err, watchlist.ErrTickerNoEncontrado):
		responderError(c, http.StatusUnprocessableEntity, "ticker_no_encontrado", "La acción no está en el catálogo de mercados.")
	case errors.Is(err, watchlist.ErrTickerNoHabilitado):
		responderError(c, http.StatusUnprocessableEntity, "ticker_no_habilitado", "La acción está deshabilitada para operar.")
	case errors.Is(err, watchlist.ErrCatalogoNoDisponible):
		h.base.log.Warn("ms02 no respondió al validar un ticker de la watchlist", "error", err)
		responderError(c, http.StatusServiceUnavailable, "catalogo_no_disponible",
			"No se pudo confirmar la acción con el catálogo de mercados; intente de nuevo.")
	default:
		h.base.log.Error("error interno", "ruta", c.FullPath(), "error", err)
		responderError(c, http.StatusInternalServerError, "error_interno", "No se pudo completar la operación.")
	}
}
