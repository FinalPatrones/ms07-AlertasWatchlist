// Package api expone las reglas de alerta de precio por HTTP (Gin). El JWT lo
// valida inf01 con auth_request; aquí llega el usuario en X-Usuario-* y la
// Politica de acceso decide si puede usar las alertas.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/acceso"
	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

// Casos son los casos de uso que necesita la API.
type Casos interface {
	Crear(ctx context.Context, usuarioID uuid.UUID, n alertas.NuevaRegla) (alertas.Regla, error)
	Listar(ctx context.Context, usuarioID uuid.UUID) ([]alertas.Regla, error)
	Actualizar(ctx context.Context, usuarioID, id uuid.UUID, c alertas.CambiosRegla) (alertas.Regla, error)
	Eliminar(ctx context.Context, usuarioID, id uuid.UUID) error
	Historial(ctx context.Context, usuarioID, id uuid.UUID) ([]alertas.Disparo, error)
	Reindexar(ctx context.Context) (alertas.ResultadoReindexar, error)
	Config() alertas.Config
}

const claveIdentidad = "identidad"

// Registrar agrega las rutas de alertas al router.
func Registrar(r gin.IRouter, c Casos, politica acceso.Politica, log *slog.Logger) {
	h := &manejador{c: c, politica: politica, log: log}
	g := r.Group("/alertas", h.identidad, h.permitir)
	g.GET("", h.listar)
	g.POST("", h.crear)
	g.PATCH("/:id", h.actualizar)
	g.DELETE("/:id", h.eliminar)
	g.GET("/:id/historial", h.historial)
	r.POST("/admin/alertas/reindexar", h.identidad, h.soloAdministrador, h.reindexar)
}

type manejador struct {
	c        Casos
	politica acceso.Politica
	log      *slog.Logger
}

// ReglaJSON es el esquema público de una regla. Los ejemplos son ficticios.
type ReglaJSON struct {
	ID              string     `json:"id" example:"3f0c7a52-8d1e-4b6a-9c2f-5e7d8a9b0c1d"`
	Ticker          string     `json:"ticker" example:"AAPL"`
	Direccion       string     `json:"direccion" enum:"SOBRE,BAJO" example:"SOBRE" description:"SOBRE: precio ≥ umbral · BAJO: precio ≤ umbral."`
	Umbral          string     `json:"umbral" example:"230.5" description:"Texto decimal, hasta 4 decimales."`
	Recurrente      bool       `json:"recurrente" example:"false" description:"false: se dispara una vez y queda DISPARADA. true: se repite con enfriamiento."`
	Estado          string     `json:"estado" enum:"ACTIVA,PAUSADA,DISPARADA" example:"ACTIVA"`
	CreadaEn        time.Time  `json:"creadaEn" example:"2026-11-09T14:00:00Z"`
	ActualizadaEn   time.Time  `json:"actualizadaEn" example:"2026-11-09T14:00:00Z"`
	UltimoDisparoEn *time.Time `json:"ultimoDisparoEn" description:"null si nunca se ha cumplido."`
	Disparos        int        `json:"disparos" example:"0"`
}

// ListaJSON es la respuesta de GET /alertas.
type ListaJSON struct {
	Reglas        []ReglaJSON `json:"reglas"`
	MaximoActivas int         `json:"maximoActivas" example:"50" description:"Reglas ACTIVA permitidas por usuario."`
	Enfriamiento  int         `json:"enfriamientoSegundos" example:"900" description:"Espera entre dos avisos de una regla recurrente."`
}

// DisparoJSON es una vez que la regla se cumplió.
type DisparoJSON struct {
	ID         string    `json:"id" example:"9b1d2c3e-4f50-4a6b-8c7d-0e1f2a3b4c5d"`
	Precio     string    `json:"precio" example:"231.45"`
	OcurridoEn time.Time `json:"ocurridoEn" example:"2026-11-09T15:00:00Z"`
}

// HistorialJSON es la respuesta de GET /alertas/{id}/historial.
type HistorialJSON struct {
	ReglaID  string        `json:"reglaId" example:"3f0c7a52-8d1e-4b6a-9c2f-5e7d8a9b0c1d"`
	Disparos []DisparoJSON `json:"disparos"`
}

// ReindexarJSON es la respuesta de POST /admin/alertas/reindexar.
type ReindexarJSON struct {
	Reglas  int `json:"reglas" example:"42" description:"Reglas ACTIVA escritas en el índice de db05."`
	Tickers int `json:"tickers" example:"7"`
}

// ErrorJSON es el cuerpo de los errores.
type ErrorJSON struct {
	Error   string `json:"error" example:"datos_invalidos" description:"Código estable del error."`
	Mensaje string `json:"mensaje" example:"umbral fuera de rango: mayor que 0 y hasta 1000000000"`
}

// CrearJSON es el cuerpo de POST /alertas.
type CrearJSON struct {
	Ticker     string          `json:"ticker" required:"true" example:"AAPL"`
	Direccion  string          `json:"direccion" required:"true" enum:"SOBRE,BAJO" example:"SOBRE"`
	Umbral     decimal.Decimal `json:"umbral" required:"true" type:"string" example:"230.50" description:"Número o texto decimal; mayor que 0, hasta 4 decimales."`
	Recurrente bool            `json:"recurrente" example:"false"`
}

// ActualizarJSON es el cuerpo de PATCH /alertas/{id}: solo los campos enviados cambian.
type ActualizarJSON struct {
	Direccion  *string          `json:"direccion,omitempty" enum:"SOBRE,BAJO"`
	Umbral     *decimal.Decimal `json:"umbral,omitempty" type:"string" example:"225"`
	Recurrente *bool            `json:"recurrente,omitempty"`
	Estado     *string          `json:"estado,omitempty" enum:"ACTIVA,PAUSADA" description:"PAUSADA la saca de la evaluación; ACTIVA la reanuda o reactiva una DISPARADA."`
}

func aJSON(r alertas.Regla) ReglaJSON {
	return ReglaJSON{
		ID: r.ID.String(), Ticker: r.Ticker, Direccion: string(r.Direccion), Umbral: r.Umbral.String(),
		Recurrente: r.Recurrente, Estado: string(r.Estado), CreadaEn: r.CreadaEn.UTC(), ActualizadaEn: r.ActualizadaEn.UTC(),
		UltimoDisparoEn: r.UltimoDisparoEn, Disparos: r.Disparos,
	}
}

func (h *manejador) identidad(c *gin.Context) {
	ident, err := acceso.DesdeCabeceras(c.Request.Header)
	if err != nil {
		responderError(c, http.StatusUnauthorized, "sin_identidad", "Falta el usuario: la petición debe pasar por /api con un JWT válido.")
		return
	}
	c.Set(claveIdentidad, ident)
	c.Next()
}

func (h *manejador) permitir(c *gin.Context) {
	if err := h.politica.Permitir(usuario(c)); err != nil {
		if errors.Is(err, acceso.ErrPremiumRequerido) {
			responderError(c, http.StatusForbidden, "premium_requerido", "Las alertas de precio son parte del plan Premium.")
			return
		}
		responderError(c, http.StatusForbidden, "sin_permiso", "No puede usar las alertas.")
		return
	}
	c.Next()
}

func (h *manejador) soloAdministrador(c *gin.Context) {
	if !usuario(c).TieneRol(acceso.RolAdministrador) {
		responderError(c, http.StatusForbidden, "sin_permiso", "Solo un administrador puede reindexar.")
		return
	}
	c.Next()
}

func usuario(c *gin.Context) acceso.Identidad {
	v, _ := c.Get(claveIdentidad)
	ident, _ := v.(acceso.Identidad)
	return ident
}

func (h *manejador) listar(c *gin.Context) {
	reglas, err := h.c.Listar(c.Request.Context(), usuario(c).UsuarioID)
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	cfg := h.c.Config()
	out := ListaJSON{Reglas: make([]ReglaJSON, 0, len(reglas)), MaximoActivas: cfg.MaxActivasPorUsuario,
		Enfriamiento: int(cfg.Enfriamiento.Seconds())}
	for _, r := range reglas {
		out.Reglas = append(out.Reglas, aJSON(r))
	}
	c.JSON(http.StatusOK, out)
}

func (h *manejador) crear(c *gin.Context) {
	var cuerpo CrearJSON
	if err := c.ShouldBindJSON(&cuerpo); err != nil {
		responderError(c, http.StatusBadRequest, "datos_invalidos", "Cuerpo JSON inválido: ticker, direccion, umbral y recurrente.")
		return
	}
	r, err := h.c.Crear(c.Request.Context(), usuario(c).UsuarioID, alertas.NuevaRegla{
		Ticker: cuerpo.Ticker, Direccion: alertas.Direccion(cuerpo.Direccion), Umbral: cuerpo.Umbral, Recurrente: cuerpo.Recurrente,
	})
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	c.Header("Location", "/alertas/"+r.ID.String())
	c.JSON(http.StatusCreated, aJSON(r))
}

func (h *manejador) actualizar(c *gin.Context) {
	id, ok := idDeRuta(c)
	if !ok {
		return
	}
	var cuerpo ActualizarJSON
	if err := c.ShouldBindJSON(&cuerpo); err != nil {
		responderError(c, http.StatusBadRequest, "datos_invalidos", "Cuerpo JSON inválido: direccion, umbral, recurrente o estado.")
		return
	}
	cambios := alertas.CambiosRegla{Umbral: cuerpo.Umbral, Recurrente: cuerpo.Recurrente}
	if cuerpo.Direccion != nil {
		d := alertas.Direccion(*cuerpo.Direccion)
		cambios.Direccion = &d
	}
	if cuerpo.Estado != nil {
		e := alertas.Estado(*cuerpo.Estado)
		cambios.Estado = &e
	}
	r, err := h.c.Actualizar(c.Request.Context(), usuario(c).UsuarioID, id, cambios)
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	c.JSON(http.StatusOK, aJSON(r))
}

func (h *manejador) eliminar(c *gin.Context) {
	id, ok := idDeRuta(c)
	if !ok {
		return
	}
	if err := h.c.Eliminar(c.Request.Context(), usuario(c).UsuarioID, id); err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *manejador) historial(c *gin.Context) {
	id, ok := idDeRuta(c)
	if !ok {
		return
	}
	disparos, err := h.c.Historial(c.Request.Context(), usuario(c).UsuarioID, id)
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	out := HistorialJSON{ReglaID: id.String(), Disparos: make([]DisparoJSON, 0, len(disparos))}
	for _, d := range disparos {
		out.Disparos = append(out.Disparos, DisparoJSON{ID: d.ID.String(), Precio: d.Precio.String(), OcurridoEn: d.OcurridoEn.UTC()})
	}
	c.JSON(http.StatusOK, out)
}

func (h *manejador) reindexar(c *gin.Context) {
	res, err := h.c.Reindexar(c.Request.Context())
	if err != nil {
		h.responderErrorDominio(c, err)
		return
	}
	h.log.Info("índice de alertas reconstruido", "reglas", res.Reglas, "tickers", res.Tickers, "por", usuario(c).UsuarioID)
	c.JSON(http.StatusOK, ReindexarJSON{Reglas: res.Reglas, Tickers: res.Tickers})
}

func idDeRuta(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		responderError(c, http.StatusNotFound, "regla_no_encontrada", "La regla no existe.")
		return uuid.Nil, false
	}
	return id, true
}

func (h *manejador) responderErrorDominio(c *gin.Context, err error) {
	var v *alertas.ErrorValidacion
	switch {
	case errors.As(err, &v):
		responderError(c, http.StatusBadRequest, "datos_invalidos", v.Mensaje)
	case errors.Is(err, alertas.ErrNoEncontrada):
		responderError(c, http.StatusNotFound, "regla_no_encontrada", "La regla no existe.")
	case errors.Is(err, alertas.ErrLimiteReglas):
		responderError(c, http.StatusConflict, "limite_reglas",
			"Llegó al máximo de reglas activas: pause o elimine una antes de crear otra.")
	case errors.Is(err, alertas.ErrTickerNoEncontrado):
		responderError(c, http.StatusUnprocessableEntity, "ticker_no_encontrado", "El proveedor de datos no conoce ese ticker.")
	default:
		h.log.Error("error interno", "ruta", c.FullPath(), "error", err)
		responderError(c, http.StatusInternalServerError, "error_interno", "No se pudo completar la operación.")
	}
}

func responderError(c *gin.Context, estado int, codigo, mensaje string) {
	c.AbortWithStatusJSON(estado, ErrorJSON{Error: codigo, Mensaje: mensaje})
}
