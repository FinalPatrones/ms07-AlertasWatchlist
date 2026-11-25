# 2026-11-24 · Pausar y reanudar alertas con los eventos de ms11

Rama: `feat/ms07/premium/eventos-suscripcion`. Referencias: HU-45, RF-17, E20 y E21.

## Problema

La política `SoloPremium` bloquea la API a quien no es premium, pero las reglas se evalúan en segundo plano con cada tick. Si alguien deja de pagar, sus alertas seguirían disparándose y avisándole.

## Qué se hizo

- **Consumidor** de `ms07.eventos` en `/soporte` (`internal/eventos/consumidor.go`), con el mismo patrón que ms13: reconexión, prefetch 10, DLQ para lo inválido y 3 reintentos con espera creciente si db01 falla. La cola y sus enlaces ya los crea inf05 (`inf02_consumidores.ms07`).
- **Dominio** (`internal/alertas/premium.go`):
  - `SuscripcionCancelada` con `cancelarAlFinal: false`, o con `periodoFin` ya pasado → **pausar**.
  - `SuscripcionCancelada` con `cancelarAlFinal: true` y `periodoFin` futuro → **nada**: pagó hasta esa fecha, y ms11 manda otra cancelación (`false`) cuando la suscripción termina.
  - `SuscripcionActivada` → **reanudar**.
- **db01** (migración 003):
  - `regla_alerta.pausada_por_sistema` distingue la pausa de ms07 de la del usuario.
  - `evento_procesado` hace de inbox (idempotencia por `eventId`).
  - `suscripcion_usuario` guarda el último `ocurridoEn` aplicado por usuario, para descartar uno más viejo que llegue tarde.
- **Reanudar** respeta `ALERTAS_MAX_ACTIVAS`: primero las más antiguas; las que no caben siguen marcadas y se reanudan con el siguiente evento.
- **Cambio del usuario** (`PATCH`) sobre una regla le quita la marca: su decisión gana.
- El índice de db05 y las suscripciones a ticks se ajustan igual que con un `PATCH`.

## Pruebas

- Dominio y servicio con dobles; consumidor con acuses falsos.
- `AplicarSuscripcion` contra PostgreSQL real (`MS07_PG_PRUEBAS`): pausa, repetido, viejo, límite, pausa manual y edición del usuario.
- Consumo real de RabbitMQ con `RABBIT_URL_PRUEBAS` (CI).
- Cobertura total: 89 %.

## Activar en producción

Desplegar primero el frontend con la pantalla de pago (AUD-203) y comprobar que un usuario puede volverse premium. Después poner `ALERTAS_SOLO_PREMIUM=true` en Infisical `prod` `/ms07` y correr inf05 con la etiqueta `secretos`.
