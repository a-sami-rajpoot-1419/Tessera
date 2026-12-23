.PHONY: build test lint tidy smoke

BIN := tessera

build:
	go build -o bin/$(BIN) ./cmd/tessera

test:
	go test -race -count=1 ./...

lint:
	go vet ./...

tidy:
	go mod tidy

smoke: build
	./bin/$(BIN) --help
