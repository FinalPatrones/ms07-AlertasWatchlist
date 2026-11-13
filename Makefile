# Calidad de ms07 en local. Lo mismo corre en GitHub Actions en los PR hacia main
# (.github/workflows/calidad.yml). Requiere Go 1.25 o superior.
#   make calidad       go build + go vet + staticcheck + golangci-lint + pruebas (cobertura >= 80 %)
#   make bases         levanta PostgreSQL y RabbitMQ temporales e imprime las variables de prueba
#   make integracion   levanta ms07 contra esa base y corre la colección Postman (requiere npx)
#   make local         levanta ms07 en local contra la base de `make bases`
#
# Las pruebas de internal/postgres e internal/app usan PostgreSQL real con
# MS07_PG_PRUEBAS (una base desechable: se borran sus tablas) y la del publicador,
# RabbitMQ con RABBIT_URL_PRUEBAS. Sin esas variables se omiten. -p 1: comparten la base.

STATICCHECK   ?= honnef.co/go/tools/cmd/staticcheck@v0.7.0
GOLANGCI_LINT ?= github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.0
COBERTURA_MIN ?= 80
PUERTO        ?= 8107
IT_PG         ?= 15432
IT_RABBIT     ?= 15673
PG_LOCAL      ?= postgres://postgres:pruebas@127.0.0.1:$(IT_PG)/bd_alertas?sslmode=disable
RABBIT_LOCAL  ?= amqp://guest:guest@127.0.0.1:$(IT_RABBIT)/

.PHONY: calidad build vet staticcheck lint pruebas bases bases-detener integracion local

calidad: build vet staticcheck lint pruebas

build:
	go build ./...

vet:
	go vet ./...

staticcheck:
	go run $(STATICCHECK) ./...

lint:
	go run $(GOLANGCI_LINT) run ./...

pruebas:
	go test -p 1 -race -count=1 -coverpkg=./... -coverprofile=cobertura.out ./...
	@go tool cover -func=cobertura.out | awk -v min=$(COBERTURA_MIN) \
		'/^total:/ { sub("%", "", $$3); printf "Cobertura total: %s %% (mínimo %s %%)\n", $$3, min; if ($$3+0 < min) exit 1 }'

bases:
	@docker run -d --rm --name ms07-it-pg -p 127.0.0.1:$(IT_PG):5432 -e POSTGRES_PASSWORD=pruebas \
		-e POSTGRES_DB=bd_alertas postgres:18-alpine > /dev/null
	@docker run -d --rm --name ms07-it-rabbit -p 127.0.0.1:$(IT_RABBIT):5672 rabbitmq:4-alpine > /dev/null
	@until docker exec ms07-it-pg pg_isready -U postgres -q; do sleep 1; done
	@echo "export MS07_PG_PRUEBAS='$(PG_LOCAL)' RABBIT_URL_PRUEBAS='$(RABBIT_LOCAL)'"

bases-detener:
	@docker stop ms07-it-pg ms07-it-rabbit > /dev/null 2>&1 || true

local:
	DATABASE_URL='$(PG_LOCAL)' MS03_URL=no MS02_URL=no PUERTO=$(PUERTO) go run ./cmd/servidor

# ms07 con db01 real (sin db04, db05 ni inf02: índice en memoria y eventos en el
# outbox) y la colección contra http://localhost:$(PUERTO), con X-Usuario-* como inf01.
integracion:
	@go build -o bin/servidor ./cmd/servidor
	@DATABASE_URL='$(PG_LOCAL)' MS03_URL=no MS02_URL=no PUERTO=$(PUERTO) ./bin/servidor > bin/servidor.log 2>&1 & \
	pid=$$!; trap 'kill $$pid' EXIT; \
	for i in $$(seq 1 30); do curl -fsS http://localhost:$(PUERTO)/salud > /dev/null 2>&1 && break; sleep 0.5; done; \
	npx -y newman run postman/ms07-alertas.postman_collection.json -e postman/local.postman_environment.json
