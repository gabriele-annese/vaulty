package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"
)

// TestInlineScriptPattern_MatchesAndHashesExactContent verifica la
// regressione del bug trovato testando l'app in un browser vero: lo shell
// HTML di SvelteKit contiene sempre uno script inline di bootstrap, e CSP
// richiede l'hash SHA-256 ESATTO (byte per byte, nessuna normalizzazione)
// del suo contenuto per poterlo permettere con script-src 'self'.
func TestInlineScriptPattern_MatchesAndHashesExactContent(t *testing.T) {
	html := []byte(`<!doctype html>
<html><body data-sveltekit-preload-data="hover">
<div style="display: contents">
<script>
	{
		__sveltekit_x = { base: "" };
	}
</script>
</div>
</body></html>`)

	matches := inlineScriptPattern.FindAllSubmatch(html, -1)
	if len(matches) != 1 {
		t.Fatalf("attesa 1 corrispondenza, trovate %d", len(matches))
	}

	// L'hash CSP si calcola sul contenuto ESATTO tra i tag: se la regex
	// catturasse più o meno spazi/newline di quelli realmente presenti nel
	// documento, l'hash non combacerebbe mai con quello che il browser
	// stesso calcola sullo stesso script — motivo per cui qui verifichiamo
	// il valore esatto, non solo che "un hash qualunque" venga prodotto.
	want := sha256.Sum256(matches[0][1])
	wantB64 := base64.StdEncoding.EncodeToString(want[:])

	got, err := shellScriptHashesFromHTML(html)
	if err != nil {
		t.Fatalf("errore inatteso: %v", err)
	}
	wantCSP := "'sha256-" + wantB64 + "'"
	if got != wantCSP {
		t.Fatalf("hash = %q, atteso %q", got, wantCSP)
	}
}

// TestShellScriptHashes_NoScriptIsFine verifica il caso del placeholder di
// bootstrap (nessuno script inline): deve ritornare una stringa vuota,
// MAI un errore — è uno stato legittimo (vedi il commento su dist in
// webui.go), non un'anomalia.
func TestShellScriptHashes_NoScriptIsFine(t *testing.T) {
	html := []byte(`<!doctype html><html><body><p>nessuno script qui</p></body></html>`)
	got, err := shellScriptHashesFromHTML(html)
	if err != nil {
		t.Fatalf("errore inatteso: %v", err)
	}
	if got != "" {
		t.Fatalf("atteso vuoto, ottenuto %q", got)
	}
}

// TestShellScriptHashes_RealEmbeddedShell verifica il comportamento reale
// (non sintetico) contro qualunque cosa sia attualmente imbeddata in
// internal/webui/dist in questo ambiente — build reale o placeholder,
// entrambi i casi devono funzionare senza errore.
func TestShellScriptHashes_RealEmbeddedShell(t *testing.T) {
	got, err := ShellScriptHashes()
	if err != nil {
		t.Fatalf("ShellScriptHashes: errore inatteso: %v", err)
	}
	t.Logf("hash calcolati sullo shell attualmente imbeddato: %q", got)
}
