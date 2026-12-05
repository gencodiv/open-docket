.PHONY: build test vet fmt install clean

build:
	go build -o bin/open-docket ./cmd/open-docket

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

install:
	go install ./cmd/open-docket

clean:
	rm -rf bin
