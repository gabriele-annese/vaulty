package vault

import "net/http"

// Routes registra il mux di questo package. Nota di integrazione (vedi
// CONTRACTS.md, fine sezione internal/vault): a differenza di
// internal/api.Routes() e internal/auth.Routes(), QUESTO Routes() non
// compone da solo auth.RequireSession/RequireCompanyMember — chi assembla
// il server finale (cmd/server/main.go) lo fa dall'esterno, esattamente
// come comporrebbe qualunque altro middleware trasversale. Il motivo è che
// internal/vault non dovrebbe dover conoscere la configurazione di
// auth.SessionStore/CSRF solo per cablare la propria catena: ogni handler
// qui dentro si limita ad assumere che, quando viene eseguito, la sessione
// sia già nel context (e verifica comunque ok, difesa in profondità — vedi
// requireSession in vault.go).
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// Identità crittografica dell'utente.
	mux.HandleFunc("PUT /api/me/identity", s.putIdentity)
	mux.HandleFunc("GET /api/me/identity", s.getIdentity)
	mux.HandleFunc("PUT /api/me/identity/passphrase", s.putIdentityPassphrase)

	// Vault personale.
	mux.HandleFunc("GET /api/vault/personal", s.getPersonalVault)
	mux.HandleFunc("PUT /api/vault/personal/key", s.putPersonalKey)
	mux.HandleFunc("GET /api/vault/personal/key", s.getPersonalKey)
	mux.HandleFunc("GET /api/vault/personal/items", s.listPersonalItems)
	mux.HandleFunc("POST /api/vault/personal/items", s.createPersonalItem)
	mux.HandleFunc("GET /api/vault/personal/items/{id}", s.getPersonalItem)
	mux.HandleFunc("PATCH /api/vault/personal/items/{id}", s.updatePersonalItem)
	mux.HandleFunc("DELETE /api/vault/personal/items/{id}", s.deletePersonalItem)

	// Vault aziendale: stato, membership, elementi.
	mux.HandleFunc("GET /api/vault/company", s.getCompanyVault)
	mux.HandleFunc("GET /api/vault/company/key", s.getCompanyKey)
	mux.HandleFunc("GET /api/vault/company/members", s.listCompanyMembers)
	mux.HandleFunc("POST /api/vault/company/members/{userID}/key", s.putMemberKey)
	mux.HandleFunc("PUT /api/vault/company/members/{userID}/role", s.putMemberRole)
	mux.HandleFunc("GET /api/vault/company/members/{userID}/public-key", s.getMemberPublicKey)
	mux.HandleFunc("GET /api/vault/company/items", s.listCompanyItems)
	mux.HandleFunc("POST /api/vault/company/items", s.createCompanyItem)
	mux.HandleFunc("GET /api/vault/company/items/{id}", s.getCompanyItem)
	mux.HandleFunc("PATCH /api/vault/company/items/{id}", s.updateCompanyItem)
	mux.HandleFunc("DELETE /api/vault/company/items/{id}", s.deleteCompanyItem)

	// Rotazione della chiave del vault aziendale.
	mux.HandleFunc("POST /api/vault/company/rotate", s.startOrContinueRotation)
	mux.HandleFunc("GET /api/vault/company/rotate/pending-items", s.pendingRotationItems)
	mux.HandleFunc("PATCH /api/vault/company/rotate/items/{id}", s.migrateRotationItem)

	return mux
}
