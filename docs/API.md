# API — riferimento HTTP

Riferimento leggibile delle rotte HTTP esposte dal server. Le firme esatte dei
tipi Go e delle interfacce dei repository sono in `.plan/CONTRACTS.md`; i
formati crittografici (`v1.…`, `pk1.…`, `vk1.…`, `vi1.…`) sono in
`docs/FORMAT.md` e `docs/VAULT_FORMAT.md` — questo documento non li ripete,
descrive solo "quale endpoint, con quale body, con quale guardia".

Convenzioni valide ovunque sotto:
- Tutti i body di richiesta/risposta sono JSON (`Content-Type:
  application/json`), salvo dove indicato.
- "Sessione" = cookie `vaulty_session` (`HttpOnly; Secure; SameSite=Lax`,
  vedi `internal/auth`). Senza sessione valida: `401`.
- "CSRF" = header `X-Vaulty-CSRF` con lo stesso valore di `csrf_token`
  ricevuto da `GET /api/me`, richiesto su ogni `POST`/`PUT`/`PATCH`/`DELETE`
  che modifica stato lato server (mai sulle `GET`).
- "Membro aziendale" = sessione valida + `is_company_member == true` (riletto
  dal claim `groups` di Keycloak a ogni login, gruppo `/azienda`). Senza
  questo: `403` sulle rotte `/api/vault/company/*`.
- Il server non distingue mai, nelle risposte di errore, tra "non esiste" e
  "esiste ma non è tuo": sempre `404`, per non rivelare l'esistenza di una
  risorsa a chi non dovrebbe vederla.

## Link temporanei (nessuna autenticazione in lettura)

| Metodo e path | Guardia | Descrizione |
|---|---|---|
| `POST /api/secrets` | sessione + CSRF | Crea un link temporaneo. Body: `{"payload": "v1....", "ttl_seconds": N, "burn_after_read": true\|false}` (payload già cifrato lato client, mai testo in chiaro; `burn_after_read` opzionale, **default `true` se assente**). Risposta: `{"id": "...", "expires_at": "..."}`. Rate limit per IP (`VAULTY_RL_CREATE_RPM`/`BURST`, default 5/min burst 3). |
| `POST /api/secrets/{id}/reveal` | **nessuna** (D10, deliberato) | Consuma il link **se e solo se è stato creato con `burn_after_read:true`** (il default): prima lettura riuscita, ogni lettura successiva `404`. Con `burn_after_read:false` il link resta leggibile più volte, fino alla scadenza naturale (`ttl_seconds`) — vedi `docs/FORMAT.md`. **Sempre POST, mai GET** — una GET verrebbe precaricata da bot di anteprima (Slack/Teams/client email), consumando un segreto one-time prima che il destinatario lo veda. Rate limit per IP (default 20/min burst 10). |
| `GET /healthz` | nessuna | `200 ok`, fuori da ogni rate limit. Usato anche da `/vaulty --healthcheck` nel container (vedi `docs/DEPLOY.md`). |

## Sessione e login (BFF Keycloak)

| Metodo e path | Guardia | Descrizione |
|---|---|---|
| `GET /auth/login` | nessuna | Redirect verso Keycloak (Authorization Code + PKCE S256). |
| `GET /auth/callback` | nessuna (valida state/nonce/PKCE lato server) | Callback OIDC: verifica firma JWKS, `iss`/`aud`, provisiona l'utente se nuovo (rispettando `VAULTY_MAX_USERS`), rilegge `groups`→`is_company_member`, crea la sessione, redirige a `VAULTY_PUBLIC_BASE_URL` (**sempre la root, non la destinazione originale** — limite noto, vedi `.plan/PLAN.md`). |
| `POST /auth/logout` | sessione + CSRF | Distrugge la sessione locale, risponde con l'URL di `end_session` di Keycloak (RP-Initiated Logout) perché il client navighi lì. |
| `GET /api/me` | sessione | `{"user_id","email","is_company_member","csrf_token","has_vault_identity"}` — è la fonte sia del token CSRF da riusare sia del flag che decide se mostrare l'onboarding crittografico. |

## Identità crittografica (coppia di chiavi X25519 per utente)

| Metodo e path | Guardia | Descrizione |
|---|---|---|
| `PUT /api/me/identity` | sessione + CSRF | Onboarding, **una sola volta**: `{"public_key","encrypted_private_key"}`. `409` se l'identità esiste già (la chiave pubblica non si cambia mai: romperebbe ogni wrap esistente verso questo utente). |
| `GET /api/me/identity` | sessione | `{"public_key","encrypted_private_key"}` o `404` se non ancora fatto l'onboarding. |
| `PUT /api/me/identity/passphrase` | sessione + CSRF | Cambio della passphrase di sblocco: `{"encrypted_private_key"}` — **solo la chiave privata ri-cifrata**, mai la pubblica. `404` se l'identità non esiste ancora (non è un "crea", richiede l'onboarding già fatto). |

## Vault personale

| Metodo e path | Guardia | Descrizione |
|---|---|---|
| `GET /api/vault/personal` | sessione | Stato: esiste già, `key_version` corrente. |
| `PUT /api/vault/personal/key` | sessione + CSRF | Bootstrap, una sola volta: `{"wrapped_key"}` (chiave simmetrica del vault, wrappata con la chiave pubblica dell'utente stesso). |
| `GET /api/vault/personal/key` | sessione | `{"wrapped_key","key_version"}` o `404` se mai inizializzato — necessario a ogni refresh, per rileggere la chiave già wrappata senza doverla rigenerare. |
| `GET /api/vault/personal/items` | sessione | Elenco (solo ciphertext — il client decifra, il server non vede mai il contenuto). |
| `POST /api/vault/personal/items` | sessione + CSRF | Crea: `{"key_version","ciphertext"}`. |
| `GET /api/vault/personal/items/{id}` | sessione | Singolo elemento. |
| `PATCH /api/vault/personal/items/{id}` | sessione + CSRF | Aggiorna il ciphertext. |
| `DELETE /api/vault/personal/items/{id}` | sessione + CSRF | Elimina. |

## Vault aziendale (richiede `is_company_member`)

| Metodo e path | Guardia | Descrizione |
|---|---|---|
| `GET /api/vault/company` | membro | Stato del vault condiviso (unico per tutta l'organizzazione). |
| `GET /api/vault/company/key?version=N` | membro | `{"wrapped_key","key_version"}` per la versione del chiamante (`N` opzionale, default la versione corrente); `404` se il chiamante non ha ancora una chiave a quella versione; `400` se `version` è malformato. Serve anche per riprendere una rotazione (bisogna poter unwrappare la vecchia versione per migrare gli elementi). |
| `GET /api/vault/company/members` | membro | Membri logici del gruppo `/azienda` + chi ha/non ha ancora una chiave alla versione corrente ("membri in attesa"). |
| `GET /api/vault/company/members/{userID}/public-key` | membro | `{"public_key"}` del collega indicato, o `404` se non è membro o non ha ancora fatto l'onboarding — necessario per poter wrappare la chiave del vault per lui. |
| `POST /api/vault/company/members/{userID}/key` | membro + CSRF | Carica `{"wrapped_key"}` per `userID` alla versione corrente/in rinnovo. Richiede che **il chiamante stesso** abbia già una chiave valida a quella versione (eccetto il primo bootstrap in assoluto o l'autoabilitazione durante una rotazione, vedi sotto). `409` se qualcun altro ha già stabilito la chiave per quella stessa versione/utente in parallelo. |
| `GET /api/vault/company/items` / `POST .../items` / `GET .../items/{id}` / `PATCH .../items/{id}` / `DELETE .../items/{id}` | membro (+ CSRF su scrittura) | Stesse semantiche della sezione "Vault personale" sopra. |
| `POST /api/vault/company/rotate` | membro + CSRF | Avvia o continua una rotazione della chiave aziendale (**idempotente**: ripeterla non crea una seconda rotazione in corso, vedi D25 in `.plan/DECISIONS.md`). Risposta: `{"status":"rotating","key_version":N}`. |
| `GET /api/vault/company/rotate/pending-items` | membro | Elenco degli elementi ancora cifrati con la vecchia versione, da migrare. |
| `PATCH /api/vault/company/rotate/items/{id}` | membro + CSRF | Carica il nuovo ciphertext (versione corrente) per un elemento durante una rotazione. Quando l'ultimo elemento è migrato e ogni membro ha una chiave alla nuova versione, la rotazione si completa automaticamente (nessuna chiamata dedicata "completa rotazione"). |

Nessuno di questi endpoint restituisce mai una chiave in chiaro o un
ciphertext decifrato: ogni `wrapped_key`/`ciphertext` è opaco per il server,
la decifratura avviene sempre e solo nel browser (`web/src/lib/crypto/`).

## Funzioni che NON hanno un endpoint proprio

Import/export CSV delle credenziali e condivisione diretta di un elemento del
vault (D40, D41) **non aggiungono nessuna rotta**: non cercarle qui, non ci
sono. L'import legge il file nel browser e scrive con le normali
`POST /api/vault/{personal,company}/items`; l'export decifra lato client e
compone il file in memoria, senza mai parlare col server; la condivisione
decifra l'elemento, lo ricifra con una chiave nuova e usa il
`POST /api/secrets` che esiste dalla Fase 1. È una conseguenza diretta del
modello zero-knowledge: tutto ciò che riguarda il *contenuto* vive nel
browser, e il server continua a vedere solo blob opachi.

## Codici di stato comuni

| Codice | Significato in questa API |
|---|---|
| `400` | Body malformato o parametro non valido (es. `version` non numerico). |
| `401` | Nessuna sessione valida (cookie assente/scaduto/invalido). |
| `403` | Sessione valida ma CSRF assente/non corrispondente, oppure (sulle rotte `company/*`) non membro del gruppo `/azienda`. |
| `404` | Risorsa inesistente — **oppure esistente ma non accessibile al chiamante**: i due casi sono sempre indistinguibili dalla risposta, per non rivelare l'esistenza di dati altrui. |
| `409` | Conflitto di stato: identità già onboardata, membro che ha già una chiave per quella versione, corsa persa su un bootstrap/una rotazione (vedi D25). Non è quasi mai un errore da mostrare come fatale all'utente: nella maggior parte dei casi significa "qualcun altro ha già fatto questo, va bene così" (idempotenza). |
| `429` | Rate limit superato (solo su `create`/`reveal` dei link temporanei). |
| `500` | Errore interno — mai dovuto a un dato fornito dal client se gli altri codici sopra sono corretti; se lo vedi, vedi `docs/DEBUG.md`. |
