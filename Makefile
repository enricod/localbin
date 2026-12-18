PREFIX ?= $(HOME)/.local
BIN    := foto

.PHONY: build test vet install clean

build:
	go build -o bin/$(BIN) ./cmd/foto

test:
	go test ./...

vet:
	go vet ./...

install:
	GOBIN=$(PREFIX)/bin go install ./cmd/foto

clean:
	rm -rf bin
