package webui

import (
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHandler_ShellFallback verifica il comportamento che vale SEMPRE,
// indipendentemente dallo stato della build (placeholder o build reale):
// un path che non corrisponde a nessun file reale deve ricevere il
// contenuto di 200.html con Cache-Control: no-cache — mai la cache lunga
// pensata per gli asset con hash.
func TestHandler_ShellFallback(t *testing.T) {
	h := Handler()

	for _, p := range []string{"/", "/vault/aziendale", "/qualunque/cosa/non/esista"} {
		req := httptest.NewRequest("GET", p, nil)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)

		if rr.Code != 200 {
			t.Fatalf("%s: status = %d, atteso 200", p, rr.Code)
		}
		if got := rr.Header().Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s: Cache-Control = %q, atteso \"no-cache\"", p, got)
		}

		want, err := fs.ReadFile(FS(), shellPage)
		if err != nil {
			t.Fatalf("lettura diretta di %s fallita: %v", shellPage, err)
		}
		if rr.Body.String() != string(want) {
			t.Fatalf("%s: corpo della risposta diverso dal contenuto di %s", p, shellPage)
		}
	}
}

// TestHandler_RealAssetGetsLongCache è la regressione del bug trovato in
// Fase 3: //go:embed dist (SENZA il prefisso "all:") esclude in silenzio
// ogni file/cartella il cui nome inizia per "_" — e SvelteKit mette TUTTI
// gli asset compilati sotto "_app/". Senza "all:", questo test avrebbe
// fallito con qualunque build reale presente (nessun file trovato sotto
// "_app", quindi lo skip sotto non si sarebbe mai attivato, ma la verifica
// sul contenuto servito sarebbe fallita silenziosamente in produzione —
// motivo per cui qui verifichiamo il comportamento HTTP end-to-end, non
// solo che go:embed compili).
//
// Si attiva solo se è stata eseguita una build reale prima di questo test
// (non solo il placeholder di bootstrap): lo si capisce controllando se
// 200.html stesso referenzia "_app/" (qualunque build reale di SvelteKit lo
// fa, per caricare i propri script). Se SÌ ma "_app/" risulta comunque
// assente dal filesystem imbeddato, questo è un FALLIMENTO, non uno skip:
// è esattamente il sintomo del bug corretto in questa fase (una direttiva
// //go:embed dist, senza il prefisso "all:", esclude in silenzio ogni
// cartella il cui nome inizia per "_" — "_app" compresa — senza che
// `go build` se ne accorga).
func TestHandler_RealAssetGetsLongCache(t *testing.T) {
	fsys := FS()

	shellContent, err := fs.ReadFile(fsys, shellPage)
	if err != nil {
		t.Fatalf("lettura di %s fallita: %v", shellPage, err)
	}
	if !strings.Contains(string(shellContent), "_app/") {
		t.Skip("200.html è il placeholder di bootstrap (nessuna build reale eseguita in questo ambiente): nulla da verificare")
	}

	var assetPath string
	err = fs.WalkDir(fsys, "_app", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && assetPath == "" {
			assetPath = p
		}
		return nil
	})
	if err != nil {
		t.Fatalf("200.html referenzia asset sotto _app/, ma _app/ non è stato imbeddato affatto (vedi il commento sopra questo test): %v", err)
	}
	if assetPath == "" {
		t.Fatalf("_app/ esiste nel filesystem imbeddato ma non contiene alcun file")
	}

	want, err := fs.ReadFile(fsys, assetPath)
	if err != nil {
		t.Fatalf("lettura diretta di %s fallita: %v", assetPath, err)
	}

	h := Handler()
	req := httptest.NewRequest("GET", "/"+assetPath, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != 200 {
		t.Fatalf("GET /%s: status = %d, body = %s", assetPath, rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("GET /%s: Cache-Control = %q, atteso cache lunga", assetPath, got)
	}
	if rr.Body.String() != string(want) {
		t.Fatalf("GET /%s: contenuto servito diverso dal file reale (serviva il fallback SPA per errore)", assetPath)
	}
}
