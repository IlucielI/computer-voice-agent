.PHONY: build test lint check clean

BINARY_NAME=bin/computer-voice-agent
MAIN_PATH=./cmd/agent

build:
	@mkdir -p bin
	go build -o $(BINARY_NAME) $(MAIN_PATH)

test:
	go test -v ./...

lint:
	golangci-lint run ./...

check: lint test build

clean:
	rm -rf bin
