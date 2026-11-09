// Package indice guarda las reglas ACTIVA ordenadas por umbral para evaluarlas
// por rango en cada tick: alertas:{ticker}:sobre y alertas:{ticker}:bajo, ZSET
// con el ID de la regla como miembro y el umbral como score (db05, redis-state).
// db01 es la fuente de verdad: este índice se reconstruye con Reconstruir.
package indice

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"

	"github.com/FinalPatrones/ms07-AlertasWatchlist/internal/alertas"
)

// Prefijo de las llaves del índice.
const Prefijo = "alertas:"

// Llave devuelve el ZSET de un ticker y una dirección.
func Llave(ticker string, d alertas.Direccion) string {
	return Prefijo + ticker + ":" + strings.ToLower(string(d))
}

func puntaje(u decimal.Decimal) float64 {
	f, _ := u.Float64()
	return f
}

// Redis implementa alertas.Indice sobre db05.
type Redis struct {
	cliente redis.UniversalClient
}

// NuevoRedis crea el índice.
func NuevoRedis(c redis.UniversalClient) *Redis { return &Redis{cliente: c} }

var _ alertas.Indice = (*Redis)(nil)

// Agregar implementa alertas.Indice.
func (x *Redis) Agregar(ctx context.Context, r alertas.Regla) error {
	return x.cliente.ZAdd(ctx, Llave(r.Ticker, r.Direccion), redis.Z{Score: puntaje(r.Umbral), Member: r.ID.String()}).Err()
}

// Quitar implementa alertas.Indice. Sin ticker (regla ya borrada) la busca en
// todas las llaves del índice.
func (x *Redis) Quitar(ctx context.Context, r alertas.Regla) error {
	llaves := []string{Llave(r.Ticker, alertas.Sobre), Llave(r.Ticker, alertas.Bajo)}
	if r.Ticker == "" {
		var err error
		if llaves, err = x.llaves(ctx); err != nil {
			return err
		}
	}
	_, err := x.cliente.Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, k := range llaves {
			p.ZRem(ctx, k, r.ID.String())
		}
		return nil
	})
	return err
}

// Candidatas implementa alertas.Indice: SOBRE con umbral <= precio y BAJO con
// umbral >= precio (ZRANGEBYSCORE, sin recorrer las demás reglas).
func (x *Redis) Candidatas(ctx context.Context, ticker string, precio decimal.Decimal) ([]uuid.UUID, error) {
	p := strconvF(puntaje(precio))
	var sobre, bajo *redis.StringSliceCmd
	_, err := x.cliente.Pipelined(ctx, func(pp redis.Pipeliner) error {
		sobre = pp.ZRangeByScore(ctx, Llave(ticker, alertas.Sobre), &redis.ZRangeBy{Min: "-inf", Max: p})
		bajo = pp.ZRangeByScore(ctx, Llave(ticker, alertas.Bajo), &redis.ZRangeBy{Min: p, Max: "+inf"})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return aIDs(append(sobre.Val(), bajo.Val()...)), nil
}

// Reconstruir implementa alertas.Indice: borra las llaves actuales y escribe las
// reglas en una transacción (MULTI/EXEC).
func (x *Redis) Reconstruir(ctx context.Context, reglas []alertas.Regla) error {
	viejas, err := x.llaves(ctx)
	if err != nil {
		return err
	}
	_, err = x.cliente.TxPipelined(ctx, func(p redis.Pipeliner) error {
		if len(viejas) > 0 {
			p.Del(ctx, viejas...)
		}
		for _, r := range reglas {
			if r.EnIndice() {
				p.ZAdd(ctx, Llave(r.Ticker, r.Direccion), redis.Z{Score: puntaje(r.Umbral), Member: r.ID.String()})
			}
		}
		return nil
	})
	return err
}

func (x *Redis) llaves(ctx context.Context) ([]string, error) {
	var llaves []string
	iter := x.cliente.Scan(ctx, 0, Prefijo+"*", 500).Iterator()
	for iter.Next(ctx) {
		llaves = append(llaves, iter.Val())
	}
	return llaves, iter.Err()
}

// strconvF escribe el float sin perder precisión (el límite del rango es inclusivo).
func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func aIDs(miembros []string) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(miembros))
	for _, m := range miembros {
		if id, err := uuid.Parse(m); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// Memoria implementa alertas.Indice en memoria (sin db05: pruebas y `make local`).
type Memoria struct {
	mu     sync.Mutex
	reglas map[uuid.UUID]alertas.Regla
}

// NuevaMemoria crea el índice en memoria.
func NuevaMemoria() *Memoria { return &Memoria{reglas: map[uuid.UUID]alertas.Regla{}} }

var _ alertas.Indice = (*Memoria)(nil)

// Agregar implementa alertas.Indice.
func (m *Memoria) Agregar(_ context.Context, r alertas.Regla) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reglas[r.ID] = r
	return nil
}

// Quitar implementa alertas.Indice.
func (m *Memoria) Quitar(_ context.Context, r alertas.Regla) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.reglas, r.ID)
	return nil
}

// Candidatas implementa alertas.Indice.
func (m *Memoria) Candidatas(_ context.Context, ticker string, precio decimal.Decimal) ([]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []uuid.UUID
	for _, r := range m.reglas {
		if r.Ticker == ticker && r.Cumple(precio) {
			ids = append(ids, r.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return ids, nil
}

// Reconstruir implementa alertas.Indice.
func (m *Memoria) Reconstruir(_ context.Context, reglas []alertas.Regla) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reglas = map[uuid.UUID]alertas.Regla{}
	for _, r := range reglas {
		if r.EnIndice() {
			m.reglas[r.ID] = r
		}
	}
	return nil
}
