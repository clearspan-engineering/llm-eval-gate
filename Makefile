BINARY := bin/llm-eval-gate
VERSION ?= v0.1.0

.PHONY: build test vet clean demo

build:
	@mkdir -p bin
	go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/llm-eval-gate

test:
	go test -race -cover ./...

vet:
	go vet ./...

demo: build
	./$(BINARY) --demo || true

clean:
	rm -rf bin
