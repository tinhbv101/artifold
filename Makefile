.PHONY: css build test

css:
	tailwindcss -i internal/web/tailwind.css -o internal/web/static/app.css --minify

build: css
	GOOS=linux GOARCH=amd64 go build -o bin/teampages ./cmd/teampages

test:
	go test ./...
