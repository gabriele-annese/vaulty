  <p align="center">
  <img src="vaulty-mascotte.jpeg" alt="Vaulty mascot" width="280">
</p>

# Vaulty

Vault self-hosted **zero-knowledge** per team piccoli (≤20 persone):
condivisione di segreti tramite link temporanei a lettura unica, più un
vault personale e uno aziendale, cifrati sempre e solo lato client. Il
server non ha mai, in nessun momento, la capacità di leggere un contenuto
condiviso — vedi `docs/ARCHITETTURA.md` per il perché strutturale di questa
affermazione, non solo promesso a parole.

## Cosa fa

- **Link temporanei**: condividi un segreto (testo o file) con un link a
  lettura unica, scadenza configurabile. Chi lo apre lo consuma: una
  seconda apertura fallisce sempre. La chiave di cifratura vive nel
  fragment dell'URL (`#...`), che non viene mai inviato al server — vedi
  `docs/FORMAT.md`.
- **Vault personale**: una cassaforte cifrata per utente, sbloccata con una
  passphrase che solo l'utente conosce. La passphrase non è mai trasmessa
  né derivabile dal server: se si perde, il contenuto è irrecuperabile per
  progettazione (vedi `docs/AMMINISTRAZIONE.md`).
- **Vault aziendale**: una cassaforte condivisa fra i membri del gruppo
  Keycloak `/azienda`, con rotazione della chiave quando un membro viene
  rimosso — vedi `docs/VAULT_FORMAT.md` per il formato crittografico
  completo.
- **Autenticazione**: pattern BFF (Backend-for-Frontend) su Keycloak
  (Authorization Code + PKCE), sessioni server-side, CSRF.

## Stack

Go (stdlib `net/http`) + Postgres + Redis + Keycloak, SvelteKit 5 (SPA
statica, servita dal binario Go via `//go:embed` — un solo processo, nessun
microservizio), Caddy come reverse proxy TLS in produzione. Interfaccia scura,
tema Vantage — vedi `docs/DESIGN.md`.

## Avvio rapido (sviluppo locale)

```bash
docker compose -f deploy/compose.dev.yml up -d   # Postgres + Redis + Keycloak (realm di prova pre-importato)
make run                                          # build frontend + go run ./cmd/server
```

Vedi `docs/SVILUPPO_LOCALE.md` per i prerequisiti, le variabili d'ambiente,
e come lanciare l'intera suite di test (`make test`, Playwright incluso).

## Documentazione

| Documento | Cosa contiene |
|---|---|
| `docs/ARCHITETTURA.md` | Vista d'insieme, principio zero-knowledge, confini di fiducia. |
| `docs/API.md` | Riferimento di ogni endpoint HTTP: guardie, body, codici di stato. |
| `docs/FORMAT.md` / `docs/VAULT_FORMAT.md` | Formato crittografico dei link temporanei / del vault. |
| `docs/THREAT_MODEL.md` | Minacce considerate, confini di fiducia in dettaglio, non-garanzie esplicite. |
| `docs/SVILUPPO_LOCALE.md` | Setup locale, test, checklist "ho rotto qualcosa?". |
| `docs/DEPLOY.md` | Procedura di deploy in produzione (Docker Compose, CI/CD, rollback). |
| `docs/AMMINISTRAZIONE.md` | Gestione utenti/gruppi, rotazione chiavi, audit log, backup, recupero (o non-recupero) da passphrase persa. |
| `docs/DEBUG.md` | Problemi reali già incontrati, come riconoscerli di nuovo. |
| `docs/DESIGN.md` | Il sistema di design (tema Vantage): token, tipografia, superfici, vincoli di CSP e accessibilità. |
| `.plan/` | Piano, decisioni (`DECISIONS.md`), contratti (`CONTRACTS.md`), diario di avanzamento (`PROGRESS.md`) — il "perché" di ogni scelta non ovvia. |

## Licenza

Non ancora definita.
