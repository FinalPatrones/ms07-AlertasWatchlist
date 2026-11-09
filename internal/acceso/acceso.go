// Package acceso decide quién puede usar las alertas de ms07.
//
// El JWT lo valida inf01 (auth_request contra ms01): el servicio recibe al
// usuario en las cabeceras X-Usuario-Id, X-Usuario-Roles, X-Usuario-Estado y,
// cuando inf01 la reenvíe, X-Usuario-Premium. La Politica es un puerto: hoy
// Abierta (cualquier usuario autenticado); con ALERTAS_SOLO_PREMIUM=true pasa a
// SoloPremium sin tocar la API ni el dominio.
package acceso

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// Cabeceras que pone inf01 tras validar el token.
const (
	CabeceraID      = "X-Usuario-Id"
	CabeceraRoles   = "X-Usuario-Roles"
	CabeceraEstado  = "X-Usuario-Estado"
	CabeceraPremium = "X-Usuario-Premium"
)

// RolAdministrador es el rol de ms01 que puede reindexar.
const RolAdministrador = "ADMINISTRADOR"

// Errores de acceso.
var (
	// ErrSinIdentidad: la petición no pasó por inf01 (sin X-Usuario-Id válido).
	ErrSinIdentidad = errors.New("sin identidad")
	// ErrPremiumRequerido: la política exige premium y el usuario no lo es.
	ErrPremiumRequerido = errors.New("premium requerido")
	// ErrSinPermiso: falta el rol pedido.
	ErrSinPermiso = errors.New("sin permiso")
)

// Identidad es el usuario autenticado de la petición.
type Identidad struct {
	UsuarioID uuid.UUID
	Roles     []string
	Estado    string
	// Premium es nil si inf01 no envió X-Usuario-Premium.
	Premium *bool
}

// TieneRol dice si la identidad tiene el rol.
func (i Identidad) TieneRol(rol string) bool {
	for _, r := range i.Roles {
		if strings.EqualFold(r, rol) {
			return true
		}
	}
	return false
}

// DesdeCabeceras lee la identidad que puso inf01.
func DesdeCabeceras(h http.Header) (Identidad, error) {
	id, err := uuid.Parse(strings.TrimSpace(h.Get(CabeceraID)))
	if err != nil {
		return Identidad{}, ErrSinIdentidad
	}
	ident := Identidad{UsuarioID: id, Estado: strings.TrimSpace(h.Get(CabeceraEstado))}
	for _, r := range strings.Split(h.Get(CabeceraRoles), ",") {
		if r = strings.TrimSpace(r); r != "" {
			ident.Roles = append(ident.Roles, r)
		}
	}
	switch strings.ToLower(strings.TrimSpace(h.Get(CabeceraPremium))) {
	case "true":
		v := true
		ident.Premium = &v
	case "false":
		v := false
		ident.Premium = &v
	}
	return ident, nil
}

// Politica decide si una identidad puede usar las alertas.
type Politica interface {
	Permitir(i Identidad) error
	// Nombre aparece en /salud y en los logs.
	Nombre() string
}

// Abierta deja usar las alertas a cualquier usuario autenticado.
type Abierta struct{}

// Permitir implementa Politica.
func (Abierta) Permitir(Identidad) error { return nil }

// Nombre implementa Politica.
func (Abierta) Nombre() string { return "abierta" }

// SoloPremium exige X-Usuario-Premium: true. Sin la cabecera (inf01 aún no la
// reenvía) niega el acceso: es más seguro fallar cerrado.
type SoloPremium struct{}

// Permitir implementa Politica.
func (SoloPremium) Permitir(i Identidad) error {
	if i.Premium != nil && *i.Premium {
		return nil
	}
	return ErrPremiumRequerido
}

// Nombre implementa Politica.
func (SoloPremium) Nombre() string { return "solo_premium" }

// PoliticaPara elige la política según ALERTAS_SOLO_PREMIUM.
func PoliticaPara(soloPremium bool) Politica {
	if soloPremium {
		return SoloPremium{}
	}
	return Abierta{}
}
