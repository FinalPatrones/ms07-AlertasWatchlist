package acceso

import (
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func cabeceras(pares ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(pares); i += 2 {
		h.Set(pares[i], pares[i+1])
	}
	return h
}

func TestDesdeCabeceras(t *testing.T) {
	id := uuid.New()
	i, err := DesdeCabeceras(cabeceras(CabeceraID, id.String(), CabeceraRoles, "INVERSIONISTA, administrador",
		CabeceraEstado, "ACTIVO", CabeceraPremium, "TRUE"))
	if err != nil || i.UsuarioID != id || i.Estado != "ACTIVO" || len(i.Roles) != 2 {
		t.Fatalf("%+v %v", i, err)
	}
	if !i.TieneRol(RolAdministrador) || i.TieneRol("JUNTA") {
		t.Fatal("roles")
	}
	if i.Premium == nil || !*i.Premium {
		t.Fatal("premium")
	}
	no, _ := DesdeCabeceras(cabeceras(CabeceraID, id.String(), CabeceraPremium, "false"))
	if no.Premium == nil || *no.Premium {
		t.Fatal("premium false")
	}
	sin, _ := DesdeCabeceras(cabeceras(CabeceraID, id.String()))
	if sin.Premium != nil || len(sin.Roles) != 0 {
		t.Fatal("sin cabeceras opcionales")
	}
	for _, h := range []http.Header{{}, cabeceras(CabeceraID, "no-es-uuid")} {
		if _, err := DesdeCabeceras(h); !errors.Is(err, ErrSinIdentidad) {
			t.Fatal(err)
		}
	}
}

func TestPoliticas(t *testing.T) {
	si, no := true, false
	abierta, premium := PoliticaPara(false), PoliticaPara(true)
	if abierta.Nombre() != "abierta" || premium.Nombre() != "solo_premium" {
		t.Fatal("nombres")
	}
	for _, i := range []Identidad{{}, {Premium: &no}, {Premium: &si}} {
		if abierta.Permitir(i) != nil {
			t.Fatal("abierta deja pasar a todos")
		}
	}
	if premium.Permitir(Identidad{Premium: &si}) != nil {
		t.Fatal("premium entra")
	}
	for _, i := range []Identidad{{}, {Premium: &no}} {
		if !errors.Is(premium.Permitir(i), ErrPremiumRequerido) {
			t.Fatal("sin premium (o sin la cabecera) no entra")
		}
	}
}
