# .env создаётся tripgoctl environment start; значения экспортируем в рецепты.
ifneq (,$(wildcard ./.env))
    include .env
    export
endif

run:
	go run ./cmd/trip-service/main.go

migrate:
	@test -n "$(DATABASE_URL)" || (echo "DATABASE_URL is not set. Run 'tripgoctl environment start' first."; exit 1)
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

PROTOC_GEN_GO := $$(go tool -n protoc-gen-go)
PROTOC_GEN_GO_GRPC := $$(go tool -n protoc-gen-go-grpc)

generate:
	go tool oapi-codegen -generate types,strict-server,chi-server -include-tags Trips,Positions,Service -package api -o api/generated/api.gen.go contracts/openapi/trip-service.openapi.yaml
	mkdir -p internal/generated
	protoc \
		--plugin=protoc-gen-go=$(PROTOC_GEN_GO) \
		--plugin=protoc-gen-go-grpc=$(PROTOC_GEN_GO_GRPC) \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		-I contracts/proto \
		contracts/proto/trip/v1/trip_service.proto
	protoc \
		--plugin=protoc-gen-go=$(PROTOC_GEN_GO) \
		--plugin=protoc-gen-go-grpc=$(PROTOC_GEN_GO_GRPC) \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		--go_opt=Mpush/v1/push.proto=github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/push/v1 \
		--go-grpc_opt=Mpush/v1/push.proto=github.com/isOdin-l/HSE_GolangCourse.git/internal/generated/push/v1 \
		-I contracts/proto \
		contracts/proto/push/v1/push.proto
	go tool mockgen -version
	go generate ./...

lint:
	go tool golangci-lint run

test-unit-cover:
	go tool cover -func=coverage.out | tail -1
test-unit:
	go test -race -count=1 -coverpkg=./internal/... -coverprofile=coverage.out ./...
test-integration:
	go test -race -count=1 -tags integration -coverpkg=./internal/... -coverprofile=coverage.integration.out ./internal/repository/... ./internal/queries/... ./internal/consumer/tripcommands
test:
	make test-unit
	make test-integration
	make test-unit-cover
