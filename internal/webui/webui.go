// Package webui serve la build statica del frontend SvelteKit (una SPA),
// incorporata nel binario con //go:embed. Resta deliberatamente IGNARO di
// qualunque politica di sicurezza (CSP, HSTS, ecc.): quella vive in
// internal/api (vedi SecurityHeadersConfig.CSP e DefaultUICSP), così la
// policy di sicurezza resta in un posto solo invece di sparpagliarsi su due
// package (D16, .plan/DECISIONS.md).
package webui

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

// dist contiene la build reale di `npm --prefix web run build` quando è
// stata eseguita (vedi web/vite.config.ts: adapter-static scrive qui,
// perché una direttiva //go:embed non può referenziare ".." e quindi la
// build deve uscire direttamente dentro l'albero di questo package).
//
// Su un checkout pulito senza build frontend mai eseguita, questa cartella
// contiene solo il placeholder committato dist/200.html (vedi il
// .gitignore di radice): //go:embed richiede che la directory esista con
// ALMENO un file al momento della compilazione, altrimenti go build
// fallirebbe — il placeholder esiste apposta per questo, non per essere
// mostrato in produzione.
//
// Il prefisso "all:" è OBBLIGATORIO, non decorativo: senza di esso
// //go:embed esclude silenziosamente ogni file o cartella il cui nome
// inizia per "." o "_" — e SvelteKit mette TUTTI gli asset compilati sotto
// "_app/". Senza "all:", l'intera build verrebbe imbeddata vuota (solo
// 200.html/robots.txt) senza alcun errore di compilazione: un bug scoperto
// solo testando la risposta HTTP reale di un asset, non dal solo
// `go build`.
//
//go:embed all:dist
var dist embed.FS

// FS ritorna il filesystem della build con il prefisso "dist" tolto, così
// chi lo usa vede percorsi come "200.html"/"_app/..." e non
// "dist/200.html"/"dist/_app/...".
func FS() fs.FS {
	// fs.Sub su un embed.FS valido non fallisce mai per questo prefisso
	// fisso e noto: l'unico errore possibile sarebbe un pattern non
	// valido, non "la cartella non esiste" (quella l'ha già garantita
	// //go:embed a compile-time). Un panic qui segnalerebbe un bug di
	// programmazione (prefisso sbagliato), non una condizione runtime da
	// gestire con un errore.
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic("webui: fs.Sub(dist, \"dist\") fallita: " + err.Error())
	}
	return sub
}

// shellPage è il nome del file servito come fallback SPA per qualunque
// richiesta che non corrisponde a un asset reale: lo shell dell'app, da cui
// SvelteKit prende il controllo lato client per il proprio routing. MAI
// "index.html" (vedi web/vite.config.ts per il perché: la doc ufficiale di
// adapter-static lo sconsiglia per non confliggere con un'eventuale pagina
// prerenderizzata con quel nome).
const shellPage = "200.html"

// Handler ritorna l'http.Handler che serve la build: un asset che esiste
// davvero nel filesystem (es. "/assets/app-a1b2c3.js", con cache lunga
// perché il nome contiene già un hash di contenuto) viene servito tale e
// quale; qualunque altro path (incluso uno che SvelteKit gestirà lato
// client, es. "/vault/aziendale") riceve lo shell SPA. Questo handler non
// sa nulla delle rotte "/api/"/"/auth/"/"/healthz" di cmd/server: chi lo
// registra lo fa SOLO sul pattern "/" meno specifico, e net/http.ServeMux
// (Go 1.22+) fa già vincere i pattern più specifici per quelle — non serve
// replicare qui nessuna logica di esclusione.
func Handler() http.Handler {
	fsys := FS()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" || p == "." {
			p = shellPage
		}

		// Lo shell SPA stesso non deve MAI ricevere la cache lunga
		// pensata per gli asset con hash: il suo nome ("200.html") non
		// cambia mai, ma il suo contenuto sì a ogni deploy — altrimenti
		// senza questo controllo isRealAsset(fsys, shellPage) sarebbe
		// comunque vero (il file esiste davvero) e finirebbe nel ramo
		// sbagliato qui sotto.
		if p != shellPage && isRealAsset(fsys, p) {
			// Gli asset generati da Vite hanno già un hash di contenuto nel
			// nome (es. "app-a1b2c3.js"): un nome diverso significa
			// contenuto diverso, quindi possiamo permetterci una cache
			// lunga e immutabile senza mai rischiare di servire una
			// versione vecchia dopo un deploy.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			http.ServeFileFS(w, r, fsys, p)
			return
		}

		// Fallback SPA: qualunque altra rotta (incluse quelle che
		// SvelteKit gestirà lato client) riceve lo shell. Mai cache lunga
		// qui: il contenuto di questo file cambia a ogni deploy senza che
		// il nome cambi.
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, fsys, shellPage)
	})
}

// inlineScriptPattern cattura il contenuto di ogni <script> SENZA attributo
// src (cioè inline) nello shell HTML. SvelteKit avvia sempre l'app con uno
// script inline del genere in <body> (il bootstrap che importa i moduli
// reali) — non è un dettaglio di questo progetto, è come funziona
// l'hydration di SvelteKit stesso, e non c'è un'opzione per spostarlo in un
// file esterno. Una CSP rigida `script-src 'self'` lo blocca del tutto
// (scoperto testando l'app in un browser vero, non dai soli `go build`/
// `npm run check`/vitest: nessuno di questi esercita l'enforcement della
// CSP). Qui usiamo una regex deliberatamente semplice invece di un parser
// HTML completo: la struttura che SvelteKit genera è stabile e interamente
// sotto il nostro controllo (è il nostro output di build, non HTML
// arbitrario da terzi), quindi non serve la robustezza di un parser vero.
var inlineScriptPattern = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

// ShellScriptHashes calcola gli hash SHA-256 (formato CSP "'sha256-…'",
// pronto per essere incollato in una direttiva script-src) di OGNI script
// inline presente nello shell SPA (200.html) attualmente imbeddato. Ritorna
// una stringa vuota se non ce n'è nessuno (es. il placeholder di bootstrap,
// che non contiene script).
//
// L'hash CSP si calcola sul contenuto ESATTO del tag, byte per byte (lo
// spec non perdona spazi in più o in meno): per questo non normalizziamo
// in alcun modo il testo catturato dalla regex prima di hashearlo.
func ShellScriptHashes() (string, error) {
	raw, err := fs.ReadFile(FS(), shellPage)
	if err != nil {
		return "", fmt.Errorf("webui: lettura di %s fallita: %w", shellPage, err)
	}
	return shellScriptHashesFromHTML(raw)
}

// shellScriptHashesFromHTML è la logica pura (senza I/O), separata solo per
// poter essere testata con un HTML sintetico senza dover ricompilare con un
// contenuto diverso imbeddato — ShellScriptHashes resta l'unica funzione
// esportata, pensata per l'uso reale.
func shellScriptHashesFromHTML(raw []byte) (string, error) {
	var hashes []string
	for _, m := range inlineScriptPattern.FindAllSubmatch(raw, -1) {
		sum := sha256.Sum256(m[1])
		hashes = append(hashes, fmt.Sprintf("'sha256-%s'", base64.StdEncoding.EncodeToString(sum[:])))
	}
	return strings.Join(hashes, " "), nil
}

// isRealAsset controlla se p esiste davvero nel filesystem della build,
// come file (non directory) — una richiesta per una directory deve cadere
// nel fallback SPA, non tentare di elencarla.
func isRealAsset(fsys fs.FS, p string) bool {
	info, err := fs.Stat(fsys, p)
	return err == nil && !info.IsDir()
}
