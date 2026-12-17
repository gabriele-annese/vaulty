# Deploy in produzione

Procedura per portare Vaulty su un host reale. Per lo sviluppo locale vedi
`docs/SVILUPPO_LOCALE.md`; per l'architettura generale `docs/ARCHITETTURA.md`.
Per la gestione post-deploy (utenti, backup, recupero) vedi
`docs/AMMINISTRAZIONE.md`.

**Nessun comando di questa pagina è mai stato eseguito contro un server o un
dominio reali durante lo sviluppo** (vincolo esplicito di `.plan/PLAN.md` per
la Fase 4): tutto qui sotto è stato verificato con immagini/compose/script
reali ma locali, e con placeholder chiaramente marcati (`example.com`,
segreti generati ad-hoc). La prima esecuzione contro un host reale resta un
passo che il gestore del servizio deve compiere consapevolmente.

## Prerequisiti sull'host

- Docker + Docker Compose plugin.
- Un dominio DNS già puntato all'IP dell'host (Caddy ottiene un certificato
  TLS reale automaticamente al primo avvio — fallisce se il dominio non
  risolve o se le porte 80/443 non sono raggiungibili da Let's Encrypt).
- Porte 80, 443 (TCP+UDP per HTTP/3) libere sull'host — l'unico servizio che
  le usa è `caddy`; tutto il resto resta sulla rete interna `backend`
  (`internal: true` in `deploy/compose.prod.yml`, mai esposta all'host).

## 1. Configurazione (`deploy/.env`)

```bash
cp deploy/.env.example deploy/.env
```

Compila ogni variabile (vedi i commenti in `deploy/.env.example`): nessuna
ha un default, `compose.prod.yml` fallisce l'avvio con un errore chiaro se
una manca — per scelta (stesso principio di `cmd/server/config.go`: mai un
default silenzioso per un dominio o un segreto reale).

| Variabile | Cosa |
|---|---|
| `VAULTY_DOMAIN` | Il dominio pubblico di questa istanza (es. `vaulty.example.com`, **senza** `https://`). |
| `VAULTY_IMAGE` / `VAULTY_IMAGE_TAG` | Immagine da `release.yml` (`ghcr.io/<owner>/vaulty:<tag>`, es. `v1.2.0`). |
| `VAULTY_POSTGRES_PASSWORD` | Generare con `openssl rand -hex 32` — **non** `-base64` (vedi nota sotto). |
| `VAULTY_KEYCLOAK_ADMIN_PASSWORD` | Password dell'account admin di Keycloak (gestione utenti/gruppi, vedi `AMMINISTRAZIONE.md`). Generare con `openssl rand -hex 32`. |
| `VAULTY_KEYCLOAK_CLIENT_SECRET` | Secret del client OIDC `vaulty-bff` — va generato/letto dalla console Keycloak **dopo** il primo avvio (vedi passo 3), oppure impostato a un valore scelto a mano prima e replicato nel realm. Generare con `openssl rand -hex 32`. |

**Perché `-hex` e non `-base64`** (bug reale riscontrato in produzione): `compose.prod.yml` incolla `VAULTY_POSTGRES_PASSWORD` così com'è dentro una stringa `postgres://vaulty:${VAULTY_POSTGRES_PASSWORD}@postgres:5432/...` — nessuna codifica URL. L'alfabeto di `openssl rand -base64` include `/`, `+` e `=`: una password che contiene una `/` spezza il parsing dell'URL di connessione (fallisce con un criptico `invalid port`, perché il parser interpreta quella `/` come inizio del path invece che come parte della password). `openssl rand -hex 32` produce solo cifre esadecimali minuscole, mai caratteri speciali di URL — sempre sicura in questo contesto.

**Mai riusare i segreti di `deploy/keycloak/vaulty-realm.json`** (quelli sono
solo per `compose.dev.yml`, pubblici in questo repository).

## 2. Primo avvio

```bash
docker compose -f deploy/compose.prod.yml --env-file deploy/.env up -d
```

`caddy` resterà "in attesa" finché `app` non diventa `healthy`, che a sua
volta aspetta Postgres/Redis sani — l'ordine di avvio è gestito interamente
da `depends_on: condition: service_healthy`, nessuno script esterno
necessario per il primo avvio (a differenza degli aggiornamenti successivi,
vedi sotto).

Verifica:

```bash
docker compose -f deploy/compose.prod.yml --env-file deploy/.env ps
curl -I https://$VAULTY_DOMAIN/healthz
```

## 3. Keycloak: creare il client applicativo

Questo repository **non include un client Keycloak di produzione pronto**
(a differenza di `compose.dev.yml`, che importa un realm con un client già
configurato ma con segreti di sviluppo pubblici). Alla prima esecuzione:

1. Accedi alla console admin di Keycloak su `https://$VAULTY_DOMAIN/idp/`
   (utente `admin`, password `VAULTY_KEYCLOAK_ADMIN_PASSWORD`).
2. Crea un realm `vaulty` (o importa `deploy/keycloak/vaulty-realm.json`
   come punto di partenza, **sostituendo subito** il secret del client e le
   password degli utenti di esempio — quel file è pensato per lo sviluppo,
   non per essere usato tale e quale in produzione).
3. Verifica che gli scope-client `profile`/`email`/`groups` siano presenti
   e assegnati al client `vaulty-bff` come scope di default/opzionali (vedi
   D28 in `.plan/DECISIONS.md`: un'importazione di realm scritta a mano non
   li crea automaticamente — un sintomo tipico se manca è un login che
   fallisce con "Invalid scopes").
4. Copia il client secret generato in `deploy/.env`
   (`VAULTY_KEYCLOAK_CLIENT_SECRET`), poi:
   ```bash
   docker compose -f deploy/compose.prod.yml --env-file deploy/.env up -d app
   ```
5. Crea il gruppo `/azienda` e aggiungici gli utenti che devono avere
   accesso al vault aziendale (vedi `docs/AMMINISTRAZIONE.md`).
6. **Tema di login personalizzato** (`deploy/keycloak/themes/vaulty`, già
   montato in `compose.prod.yml`): a differenza del realm di sviluppo (che lo
   seleziona da solo via `loginTheme` nel JSON importato), il realm di
   produzione è creato a mano — vai su Realm Settings → Themes → Login theme
   → `vaulty` → Save. Se in futuro modifichi i file del tema, Keycloak in
   produzione li mette in cache: serve ricreare il container
   (`docker compose -f deploy/compose.prod.yml --env-file deploy/.env up -d
   keycloak`) perché il cambiamento sia visibile — per iterarci rapidamente
   conviene farlo prima contro `compose.dev.yml` (`start-dev`, nessuna cache).

Se l'organizzazione ha già un IdP OIDC (un altro Keycloak, Okta, Entra ID,
...): punta `VAULTY_KEYCLOAK_ISSUER_URL`/`CLIENT_ID`/`CLIENT_SECRET` lì
(variabili d'ambiente di `app` in `compose.prod.yml`) e rimuovi il servizio
`keycloak` e `deploy/postgres-init/01-keycloak-db.sql` da quel file —
`internal/auth` non ha alcuna dipendenza dal fatto che Keycloak sia
gestito da questo stesso compose (commento già presente in
`compose.prod.yml`).

## 4. Aggiornamenti successivi (deploy di una nuova versione)

**Non** rilanciare `docker compose up -d` a mano per un aggiornamento: usa
sempre `deploy/deploy.sh`, che aggiunge il controllo di salute e il
rollback automatico che un `up -d` nudo non ha:

```bash
cd deploy
VAULTY_IMAGE_TAG=v1.3.0 ./deploy.sh
```

Cosa fa (vedi i commenti nello script e D31 in `.plan/DECISIONS.md` per il
bug che ha reso necessario un `|| true` mirato su `up -d`):

1. Legge il tag **attualmente in esecuzione** direttamente dal container
   Docker (mai da un file a parte, per restare sempre sincronizzato con la
   realtà).
2. Fa il pull della nuova immagine e la distribuisce.
3. Attende fino a 60s che l'healthcheck Docker di `app` riporti `healthy`.
4. Se non lo diventa mai: torna automaticamente al tag precedente, verifica
   che quello torni sano, ed esce con stato 1 per segnalare comunque che il
   deploy richiesto è fallito (il servizio resta su, solo non aggiornato).

### Deploy automatico da GitHub Actions (`release.yml`)

Un tag `v*` pubblicato su questo repository innesca `.github/workflows/release.yml`:

1. Build multi-arch (`linux/amd64`, `linux/arm64`) e push su
   `ghcr.io/<owner>/vaulty`.
2. Firma **keyless** dell'immagine con `cosign` (identità OIDC del workflow
   stesso, registrata sul log pubblico Rekor — nessuna chiave privata da
   generare o far ruotare) + SBOM SPDX allegato.
3. Job `deploy`, **gated da un GitHub Environment `production` con
   reviewer obbligatorio** — va creato una tantum in Settings → Environments
   del repository; senza quella configurazione il job resta semplicemente
   sospeso in attesa, non esiste un modo di saltarlo dal workflow stesso.
   Dopo l'approvazione: SSH sull'host (secrets `DEPLOY_HOST`/`DEPLOY_USER`/
   `DEPLOY_SSH_KEY`/`DEPLOY_PATH`, da configurare nei secret del
   repository — **non impostati da questa sessione**, nessun valore reale
   esiste ancora) ed esecuzione di `deploy/deploy.sh` sull'host stesso.

Verificare una firma pubblicata:

```bash
cosign verify ghcr.io/<owner>/vaulty:v1.3.0 \
  --certificate-identity-regexp 'https://github.com/<owner>/vaulty/.github/workflows/release.yml@.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Backup

Vedi `docs/AMMINISTRAZIONE.md` — la cosa che conta di più da salvare è il
database Postgres dell'app (vault cifrati, non il database `keycloak`
separato che Keycloak gestisce per conto proprio).

## Rollback manuale

Se serve tornare indietro senza passare da `deploy.sh` (es. per un
downgrade deliberato, non per un healthcheck fallito):

```bash
VAULTY_IMAGE_TAG=<tag-precedente> docker compose -f deploy/compose.prod.yml --env-file deploy/.env up -d app
```

Le migrazioni del database (`internal/store/pg/migrations`) sono applicate
automaticamente all'avvio di `app` (`pg.Migrate`, prima di qualunque altra
cosa) — un rollback a una versione precedente **non annulla** migrazioni già
applicate da una versione più recente: se un downgrade del genere è
necessario, valutare prima se lo schema è compatibile all'indietro.

## Modalità manutenzione

Non serve alcuna configurazione dedicata: `deploy/Caddyfile` mostra già
automaticamente `deploy/caddy/pages/maintenance.html` (pagina statica,
nessuna dipendenza da `app` o dal database) ogni volta che `app` non
risponde (502/503/504) — è lo stesso meccanismo che entra in gioco da solo
durante un deploy o un riavvio imprevisto.

Per attivarla deliberatamente (es. prima di una migrazione delicata), sul
server:

```bash
cd deploy
docker compose -f compose.prod.yml --env-file .env stop app
```

Caddy resta su (dominio/TLS continuano a funzionare) e, non trovando `app`,
mostra la pagina di manutenzione a chiunque visiti il sito. Postgres, Redis
e Keycloak restano accesi: nessun dato toccato, è solo `app` a fermarsi.

Per tornare online:

```bash
docker compose -f compose.prod.yml --env-file .env start app
```
