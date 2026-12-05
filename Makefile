.PHONY: build test vet fmt install clean

build:
	go build -o bin/quoteweave ./cmd/quoteweave

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

install:
	go install ./cmd/quoteweave

clean:
	rm -rf bin
