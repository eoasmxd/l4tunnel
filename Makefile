BIN_DIR := bin
LDFLAGS := -s -w

.PHONY: all build gui fmt release clean

all: fmt build

build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/l4ts ./cmd/l4ts
	go build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/l4tc ./cmd/l4tc

gui:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS) -H=windowsgui" -o $(BIN_DIR)/l4tc-gui.exe ./cmd/l4tc-gui

fmt:
	go fmt ./...

release:
	bash ./package.sh

clean:
	rm -rf $(BIN_DIR) packages
