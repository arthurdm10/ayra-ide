GO   ?= go
TAGS := novulkan
BIN  := asm-ide
PKG  := ./cmd/asm-ide

.PHONY: build run test test-race vet lint clean

build:
	$(GO) build -tags $(TAGS) -o $(BIN) $(PKG)

run: build
	./$(BIN)

test:
	$(GO) test -tags $(TAGS) -v ./...

test-race:
	$(GO) test -race -tags $(TAGS) ./...

vet:
	$(GO) vet -tags $(TAGS) ./...

lint:
	golangci-lint run

clean:
	rm -f $(BIN)
