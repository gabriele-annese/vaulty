# syntax=docker/dockerfile:1
#
# Build multi-stage, pensata per un'immagine runtime distroless non-root
# (Fase 4, .plan/PLAN.md): nessuna shell, nessun package manager, nessun
# utente root nel container finale — un processo compromesso non ha
# strumenti con cui muoversi lateralmente o scrivere sul filesystem al di
# fuori di quanto esplicitamente montato.
#
# Tre stage:
#   1. frontend — build SvelteKit reale (mai il placeholder committato in
#      internal/webui/dist/200.html: qui costruiamo sempre l'app vera).
#   2. build    — compila il binario Go statico, con la build del
#      frontend già imbeddata via //go:embed (internal/webui/webui.go).
#   3. runtime  — solo il binario, sopra distroless/static nonroot.

FROM node:24-alpine AS frontend
WORKDIR /src/web

# Copiati separatamente da web/ per sfruttare la cache dei layer Docker:
# `npm ci` si riesegue solo se cambia package.json/package-lock.json, non a
# ogni modifica al codice sorgente del frontend.
COPY web/package.json web/package-lock.json ./
RUN npm ci

# adapter-static scrive in ../internal/webui/dist (relativo a web/, vedi il
# commento in web/vite.config.ts): npm run build crea quella cartella da
# sola, non serve copiare prima il placeholder committato.
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src

# go.sum/go.mod separati dal resto per la stessa ragione di package.json
# sopra: `go mod download` si riesegue solo se cambiano le dipendenze.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
# Sovrascrive il placeholder committato in internal/webui/dist con la build
# reale appena prodotta dallo stage "frontend" — dopo questa riga,
# //go:embed all:dist (internal/webui/webui.go) imbedda l'app vera.
COPY --from=frontend /src/internal/webui/dist internal/webui/dist

# ARG automatici di BuildKit: popolati anche per un build a piattaforma
# singola (non solo per `buildx build --platform` multi-arch), servono per
# poter compilare per l'architettura del target anche quando differisce da
# quella della macchina che esegue la build.
ARG TARGETOS
ARG TARGETARCH

# CGO_ENABLED=0: binario statico, requisito per poter girare sopra
# distroless/static (niente libc nell'immagine runtime). -trimpath e
# -ldflags="-s -w" riducono dimensione e rimuovono percorsi assoluti della
# macchina di build dal binario finale (igiene minima della supply chain,
# non impattano la sicurezza in modo sostanziale ma non costano nulla).
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/vaulty ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/vaulty /vaulty

# Vedi cmd/server/healthcheck.go: nessuna shell in questa immagine, quindi
# nessun `curl`/`wget` possibile — il binario stesso implementa la sonda.
# L'orchestratore (Docker/Compose/Kubernetes) può comunque leggere
# l'esito di questa HEALTHCHECK per riavviare un container bloccato.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/vaulty", "--healthcheck"]

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/vaulty"]
