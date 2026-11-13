package api

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/swaggest/openapi-go"
	"github.com/swaggest/openapi-go/openapi3"
	"github.com/swaggest/swgui"
	"github.com/swaggest/swgui/v5emb"
)

// Documentación OpenAPI 3 de ms07 (repositorios/CLAUDE.md §10): se genera desde
// los DTO de api.go y se sirve en GET /docs/openapi.json, con Swagger UI en
// GET /docs/. Detrás de inf01 se publica como /ms07/docs/ con X-Forwarded-Prefix.

const esquemaJWT = "jwt"

// Peticiones, solo para describir los parámetros en la especificación.
type peticionID struct {
	ID string `path:"id" format:"uuid" description:"ID de la regla."`
}

type peticionTicker struct {
	Ticker string `path:"ticker" example:"AAPL" description:"Símbolo de la acción (mayúsculas o minúsculas)."`
}

type peticionCrear struct {
	CrearJSON
}

type peticionActualizar struct {
	peticionID
	ActualizarJSON
}

type respuestaDoc struct {
	estado      int
	cuerpo      any
	descripcion string
}

type operacionDoc struct {
	metodo, ruta, resumen, descripcion, etiqueta string
	peticion                                     any
	respuestas                                   []respuestaDoc
}

var (
	errorIdentidad = respuestaDoc{http.StatusUnauthorized, new(ErrorJSON), "Sin usuario: la petición no pasó por inf01 (`sin_identidad`)."}
	errorPremium   = respuestaDoc{http.StatusForbidden, new(ErrorJSON),
		"Con `ALERTAS_SOLO_PREMIUM=true`, el usuario no es premium (`premium_requerido`)."}
	errorNoExiste         = respuestaDoc{http.StatusNotFound, new(ErrorJSON), "La regla no existe o es de otro usuario (`regla_no_encontrada`)."}
	errorDatos            = respuestaDoc{http.StatusBadRequest, new(ErrorJSON), "Datos inválidos (`datos_invalidos`)."}
	errorLimite           = respuestaDoc{http.StatusConflict, new(ErrorJSON), "Llegó al máximo de reglas ACTIVA (`limite_reglas`)."}
	errorPremiumWatchlist = respuestaDoc{http.StatusForbidden, new(ErrorJSON),
		"Con `ALERTAS_SOLO_PREMIUM=true`, el usuario no es premium (`premium_requerido`): la watchlist es del plan Premium."}
)

const etiquetaWatchlist = "Watchlist"

// operaciones documenta cada ruta de Registrar. TestEspecificacionCubreLasRutas
// falla si se agrega una ruta sin documentarla.
var operaciones = []operacionDoc{
	{
		metodo: http.MethodGet, ruta: "/alertas", resumen: "Reglas de alerta del usuario",
		descripcion: "Las más recientes primero, con el último disparo y cuántas veces se cumplió.",
		peticion:    nil,
		respuestas:  []respuestaDoc{{http.StatusOK, new(ListaJSON), "Reglas."}, errorIdentidad, errorPremium},
	},
	{
		metodo: http.MethodPost, ruta: "/alertas", resumen: "Crear una regla de alerta de precio",
		descripcion: "La regla queda ACTIVA y se evalúa con cada tick de ms03 (`ticks.{ticker}` en db04). Si el precio ya " +
			"cumple la condición, se dispara con el siguiente tick. Al cumplirse, ms07 publica `AlertaDisparada` (outbox → " +
			"/soporte) y ms08 avisa por el canal del evento `ALERTA_PRECIO` de las preferencias del usuario.",
		peticion: new(peticionCrear),
		respuestas: []respuestaDoc{
			{http.StatusCreated, new(ReglaJSON), "Regla creada."},
			errorDatos, errorIdentidad, errorPremium, errorLimite,
			{http.StatusUnprocessableEntity, new(ErrorJSON), "ms03 no conoce el ticker (`ticker_no_encontrado`)."},
		},
	},
	{
		metodo: http.MethodPatch, ruta: "/alertas/{id}", resumen: "Editar, pausar o reactivar una regla",
		descripcion: "Solo cambian los campos enviados. `estado: PAUSADA` la saca de la evaluación; `estado: ACTIVA` la reanuda " +
			"o reactiva una DISPARADA.",
		peticion:   new(peticionActualizar),
		respuestas: []respuestaDoc{{http.StatusOK, new(ReglaJSON), "Regla actualizada."}, errorDatos, errorIdentidad, errorPremium, errorNoExiste, errorLimite},
	},
	{
		metodo: http.MethodDelete, ruta: "/alertas/{id}", resumen: "Eliminar una regla y su historial",
		peticion:   new(peticionID),
		respuestas: []respuestaDoc{{http.StatusNoContent, nil, "Eliminada."}, errorIdentidad, errorPremium, errorNoExiste},
	},
	{
		metodo: http.MethodGet, ruta: "/alertas/{id}/historial", resumen: "Disparos de una regla",
		descripcion: "Los 100 más recientes.",
		peticion:    new(peticionID),
		respuestas:  []respuestaDoc{{http.StatusOK, new(HistorialJSON), "Historial."}, errorIdentidad, errorPremium, errorNoExiste},
	},
	{
		metodo: http.MethodGet, ruta: "/watchlist", etiqueta: etiquetaWatchlist, resumen: "Acciones de la watchlist del usuario",
		descripcion: "Las agregadas más recientemente primero. El precio y el nombre de la empresa se consultan en ms03 y ms02.",
		respuestas:  []respuestaDoc{{http.StatusOK, new(WatchlistJSON), "Watchlist."}, errorIdentidad, errorPremiumWatchlist},
	},
	{
		metodo: http.MethodPost, ruta: "/watchlist/{ticker}", etiqueta: etiquetaWatchlist, resumen: "Agregar una acción a la watchlist",
		descripcion: "ms07 confirma con ms02 que la acción existe y está habilitada. Agregarla dos veces no es un error: responde " +
			"200 con la que ya estaba.",
		peticion: new(peticionTicker),
		respuestas: []respuestaDoc{
			{http.StatusCreated, new(ItemWatchlistJSON), "Agregada."},
			{http.StatusOK, new(ItemWatchlistJSON), "Ya estaba en la lista."},
			errorDatos, errorIdentidad, errorPremiumWatchlist,
			{http.StatusConflict, new(ErrorJSON), "Llegó al máximo de acciones (`limite_watchlist`)."},
			{http.StatusUnprocessableEntity, new(ErrorJSON), "ms02 no la tiene (`ticker_no_encontrado`) o está deshabilitada (`ticker_no_habilitado`)."},
			{http.StatusServiceUnavailable, new(ErrorJSON), "ms02 no respondió (`catalogo_no_disponible`)."},
		},
	},
	{
		metodo: http.MethodDelete, ruta: "/watchlist/{ticker}", etiqueta: etiquetaWatchlist, resumen: "Quitar una acción de la watchlist",
		descripcion: "Idempotente: quitar una acción que no está también responde 204.",
		peticion:    new(peticionTicker),
		respuestas:  []respuestaDoc{{http.StatusNoContent, nil, "Quitada."}, errorDatos, errorIdentidad, errorPremiumWatchlist},
	},
	{
		metodo: http.MethodPost, ruta: "/admin/alertas/reindexar", etiqueta: "Administración",
		resumen:     "Reconstruir el índice de db05 desde db01",
		descripcion: "Solo rol ADMINISTRADOR. db01 es la fuente de verdad; también se reconstruye al arrancar ms07.",
		respuestas: []respuestaDoc{
			{http.StatusOK, new(ReindexarJSON), "Índice reconstruido."}, errorIdentidad,
			{http.StatusForbidden, new(ErrorJSON), "Falta el rol ADMINISTRADOR (`sin_permiso`)."},
		},
	},
}

// Especificacion genera el JSON OpenAPI 3 de ms07.
func Especificacion() ([]byte, error) {
	r := openapi3.NewReflector()
	r.Spec.Info.
		WithTitle("ms07 · Alertas y Watchlist").
		WithVersion("1.0.0").
		WithDescription("Reglas de alerta de precio y watchlist de Acciones UD. Montos como texto decimal. Hoy cualquier " +
			"usuario autenticado puede usarlas; con ALERTAS_SOLO_PREMIUM=true solo los premium (403 premium_requerido).")
	r.Spec.WithServers(
		openapi3.Server{URL: "/api", Description: descripcionServidor("A través de inf01 (Nginx), con el JWT de ms01.")},
		openapi3.Server{URL: "/", Description: descripcionServidor("Directo al servicio (solo red backend; requiere X-Usuario-Id).")},
	)
	r.Spec.SetHTTPBearerTokenSecurity(esquemaJWT, "JWT",
		"Access token emitido por ms01. Lo valida inf01 con auth_request y reenvía X-Usuario-Id, X-Usuario-Roles y X-Usuario-Estado.")

	for _, op := range operaciones {
		oc, err := r.NewOperationContext(op.metodo, op.ruta)
		if err != nil {
			return nil, fmt.Errorf("openapi %s %s: %w", op.metodo, op.ruta, err)
		}
		etiqueta := op.etiqueta
		if etiqueta == "" {
			etiqueta = "Alertas de precio"
		}
		oc.SetTags(etiqueta)
		oc.SetSummary(op.resumen)
		oc.SetDescription(op.descripcion)
		oc.AddSecurity(esquemaJWT)
		if op.peticion != nil {
			oc.AddReqStructure(op.peticion)
		}
		for _, resp := range op.respuestas {
			oc.AddRespStructure(resp.cuerpo, func(cu *openapi.ContentUnit) {
				cu.HTTPStatus = resp.estado
				cu.Description = resp.descripcion
			})
		}
		if err := r.AddOperation(oc); err != nil {
			return nil, fmt.Errorf("openapi %s %s: %w", op.metodo, op.ruta, err)
		}
	}
	return r.Spec.MarshalJSON()
}

func descripcionServidor(s string) *string { return &s }

// prefijoValido: X-Forwarded-Prefix solo puede ser una ruta simple (p. ej. /ms07).
var prefijoValido = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)*$`)

const maxPrefijos = 8

// swaggerUI sirve Swagger UI (sin CDN) armando sus enlaces con X-Forwarded-Prefix.
type swaggerUI struct {
	mu         sync.Mutex
	porPrefijo map[string]http.Handler
}

func (s *swaggerUI) para(prefijo string) http.Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.porPrefijo[prefijo]; ok {
		return h
	}
	h := v5emb.NewHandlerWithConfig(swgui.Config{
		Title:            "ms07 · Alertas y Watchlist",
		SwaggerJSON:      prefijo + "/docs/openapi.json",
		BasePath:         prefijo + "/docs/",
		InternalBasePath: "/docs/",
	})
	if len(s.porPrefijo) < maxPrefijos {
		s.porPrefijo[prefijo] = h
	}
	return h
}

// RegistrarDocs agrega GET /docs/openapi.json y Swagger UI en /docs/.
func RegistrarDocs(r gin.IRouter) error {
	spec, err := Especificacion()
	if err != nil {
		return err
	}
	ui := &swaggerUI{porPrefijo: map[string]http.Handler{}}
	r.GET("/docs/*archivo", func(c *gin.Context) {
		if c.Param("archivo") == "/openapi.json" {
			c.Data(http.StatusOK, "application/json", spec)
			return
		}
		prefijo := strings.TrimRight(c.GetHeader("X-Forwarded-Prefix"), "/")
		if !prefijoValido.MatchString(prefijo) {
			prefijo = ""
		}
		ui.para(prefijo).ServeHTTP(c.Writer, c.Request)
	})
	return nil
}
