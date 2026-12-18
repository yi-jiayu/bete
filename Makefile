.PHONY: build build-linux start webhook

build:
	cd cmd/bete && go build -o ../../bin/bete -ldflags "-X main.commit=$(shell git rev-parse --short --verify HEAD)"

# Cross-compile for the server, which is too small to build on. The binary has no cgo dependencies.
build-linux:
	cd cmd/bete && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o bete_linux_amd64 -ldflags "-X main.commit=$(shell git rev-parse --short --verify HEAD)"
	cd cmd/recapblast && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o recapblast_linux_amd64

start: build
	bin/bete	

webhook:
	curl "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/setWebhook?url=$(shell curl localhost:4040/api/tunnels/command_line | jq -r '.public_url')/telegram/updates"

