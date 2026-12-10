.PHONY: frontend build test run

# Compila il frontend SvelteKit e lo scrive direttamente in
# internal/webui/dist (vedi web/vite.config.ts): necessario perché una
# direttiva //go:embed non può referenziare "..", quindi la build deve
# uscire dentro l'albero del package Go che la embedda, non in una cartella
# separata da cui andrebbe poi copiata.
frontend:
	npm --prefix web ci
	npm --prefix web run build

# `go build` da solo compila SEMPRE, anche senza aver mai eseguito
# `frontend` (grazie al placeholder committato in
# internal/webui/dist/200.html) — ma `make build` fa sempre la build reale
# prima, perché è quello che si vuole eseguire davvero.
build: frontend
	go build -o bin/vaulty ./cmd/server

test:
	go test -race -count=1 ./...
	npm --prefix web test

run: frontend
	go run ./cmd/server
