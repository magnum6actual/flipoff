VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
PREFIX  ?= /usr/local

.PHONY: build mac test run install uninstall clean

build:                 ## build for this machine
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/flipboardd ./cmd/flipboardd

mac:                   ## universal macOS binary (Apple silicon + Intel Mac minis)
	GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/flipboardd-darwin-arm64 ./cmd/flipboardd
	GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/flipboardd-darwin-amd64 ./cmd/flipboardd
	@if command -v lipo >/dev/null; then \
		lipo -create -output bin/flipboardd-darwin-universal bin/flipboardd-darwin-arm64 bin/flipboardd-darwin-amd64 && \
		echo "bin/flipboardd-darwin-universal"; fi

test:
	go vet ./...
	go test -race ./...

run: build             ## run in the foreground with data in ./data
	./bin/flipboardd serve --data ./data

install: build         ## copy to $(PREFIX)/bin and start at boot (asks for your password)
	sudo install -d $(PREFIX)/bin
	sudo install -m 755 bin/flipboardd $(PREFIX)/bin/flipboardd
	sudo $(PREFIX)/bin/flipboardd install

uninstall:
	sudo $(PREFIX)/bin/flipboardd uninstall
	sudo rm -f $(PREFIX)/bin/flipboardd

clean:
	rm -rf bin data
