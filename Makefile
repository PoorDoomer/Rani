.PHONY: test vet build run fmt tidy

BIN_DIR := bin

test:
	go test ./...

vet:
	go vet ./...

build:
	go build -trimpath -ldflags="-s -w" -o $(BIN_DIR)/rani ./cmd/rani
	go build -trimpath -ldflags="-s -w" -o $(BIN_DIR)/ranictl ./cmd/ranictl

# Local development in memory mode (no PostgreSQL required).
run:
	RANI_ENV=development RANI_DRIVER=memory RANI_LISTEN_ADDR=:8080 go run ./cmd/rani

fmt:
	gofmt -s -w .

tidy:
	go mod tidy
