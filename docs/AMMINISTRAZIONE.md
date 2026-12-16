# Amministrazione

Guida per chi gestisce un'istanza di Vaulty già in produzione (vedi
`docs/DEPLOY.md` per come ci si arriva). Rivolta a chi ha accesso alla
console admin di Keycloak e/o all'host — non agli utenti finali del vault.

## Gestione utenti e gruppi (Keycloak)

Vaulty non ha una propria schermata di amministrazione utenti: **ogni
gestione di identità/gruppi passa dalla console admin di Keycloak**
(`https://<dominio>/idp/`, utente `admin`). Il server Vaulty si limita a
leggere, a ogni login, chi è l'utente e a quali gruppi appartiene.

- **Aggiungere un utente**: crearlo in Keycloak (realm `vaulty`). Al primo
  login su Vaulty, il server lo **provisiona automaticamente** (crea la
  riga in `users`) — non serve alcuna azione separata nel database di
  Vaulty. Il nuovo utente dovrà poi fare l'onboarding crittografico
  (genera la propria coppia di chiavi, imposta una passphrase) alla prima
  visita del vault.
- **Dare accesso al vault aziendale**: aggiungere l'utente al gruppo
  `/azienda` in Keycloak. Il cambiamento ha effetto **al login
  successivo** (il claim `groups` è riletto a ogni autenticazione, non in
  tempo reale su una sessione già aperta) — chi è loggato in quel momento
  dovrà rifare login per vedere la voce "Vault aziendale".
- **Rimuovere un utente dal gruppo aziendale** (o disabilitarlo): stesso
  meccanismo, effetto al login successivo per l'accesso applicativo — ma
  vedi sotto "Rotazione della chiave aziendale": rimuovere l'accesso
  **non basta, da solo**, a impedire che l'ex membro legga ciò che ha già
  visto.
- **`VAULTY_MAX_USERS`** (default 20): limite di provisioning automatico al
  primo login, non un limite su utenti già esistenti. Un 21° utente nuovo
  che tenta il primo login, con il limite raggiunto, riceve un errore
  esplicito invece di essere creato. Per aumentarlo: modificare la
  variabile d'ambiente del servizio `app` e riavviarlo.

## Rotazione della chiave del vault aziendale

**Quando farla**: ogni volta che un membro con accesso al vault aziendale
viene rimosso (licenziamento, cambio ruolo, uscita dall'organizzazione).
Rimuoverlo dal gruppo `/azienda` blocca il suo accesso *futuro* alle API,
ma se ha già sbloccato il vault in passato possiede ancora, sul proprio
dispositivo o nella propria memoria, la vecchia chiave simmetrica — l'unico
modo per rendere quella chiave inutile per il contenuto *nuovo* è
rigenerarla.

**Come**: un qualunque membro aziendale rimasto, dalla schermata "Vault
aziendale" → "Rinnovo della chiave" (o `POST /api/vault/company/rotate`,
vedi `docs/API.md`). L'operazione è:

- **Idempotente**: ripeterla (anche da membri diversi, anche in parallelo)
  non crea rotazioni multiple — un vincolo a livello di database
  (`vault_key_versions_one_rotating_per_vault`, D25 in
  `.plan/DECISIONS.md`) garantisce che ce ne sia al più una in corso.
- **Riprendibile da chiunque**: se chi ha avviato la rotazione non
  completa la migrazione degli elementi (chiude il browser, perde la
  connessione), un altro membro qualsiasi può riprenderla da dove era
  rimasta, senza coordinamento esplicito.
- **Non istantanea**: ogni membro rimasto deve "autoabilitarsi" alla nuova
  versione (il client lo fa automaticamente alla prima visita della
  schermata dopo l'avvio della rotazione) e ogni elemento esistente va
  migrato (ricifrato con la nuova chiave) — con pochi elementi e pochi
  membri è una questione di secondi, interamente guidata dalla UI, mai
  un'operazione manuale sul database.

**Cosa NON protegge**: se l'ex membro ha già copiato/esportato il contenuto
in chiaro prima di essere rimosso, nessuna rotazione di chiave può
"disfare" quella copia — è un limite intrinseco di qualunque sistema di
condivisione di segreti, non specifico di Vaulty (vedi anche
`docs/THREAT_MODEL.md`, non-garanzie).

## Ultimo amministratore rimosso dal gruppo `/azienda`

Il vault aziendale ha tre ruoli (Amministratore, Collaboratore, Lettore,
vedi D38 in `.plan/DECISIONS.md`) e una guardia che rifiuta (409) qualunque
cambio di ruolo esplicito in-app che lascerebbe il vault senza nemmeno un
Amministratore. Questa guardia copre **solo** i cambi di ruolo fatti dalla
UI/API di Vaulty — **non** la rimozione automatica guidata da Keycloak: se
l'unico Amministratore rimasto viene tolto dal gruppo `/azienda` (o
disabilitato, o eliminato), Vaulty non ha modo di intercettare quell'evento
e promuovere qualcun altro al suo posto.

**Recupero**: stessa categoria degli altri recuperi manuali descritti in
questo documento — serve un intervento diretto sul database:

```sql
UPDATE vault_members SET role = 'admin'
WHERE vault_id = (SELECT id FROM vaults WHERE kind = 'company')
  AND user_id = '<uuid del nuovo amministratore>';
```

## Log di audit

Ogni operazione sensibile (onboarding identità, cambio passphrase, lettura
di una chiave di vault, creazione/modifica/eliminazione di un elemento,
avvio/completamento di una rotazione) è registrata in `audit_log`
(Postgres), con attore, azione, vault/elemento/utente-target coinvolti e
metadati — **mai contenuto cifrato o chiavi**, per costruzione
(`AuditEvent.Metadata` è popolato a mano da ogni handler, non da un dump
generico della richiesta).

Consultazione (nessuna UI dedicata oggi — query diretta):

```bash
docker compose -f deploy/compose.prod.yml --env-file deploy/.env exec postgres \
  psql -U vaulty -d vaulty -c \
  "SELECT created_at, actor_user_id, action, vault_id, item_id, target_user_id, metadata FROM audit_log ORDER BY created_at DESC LIMIT 50;"
```

## Passphrase persa (irrecuperabile per progettazione)

Se un utente perde la propria passphrase di sblocco **non esiste alcun
modo, né per l'utente né per un amministratore, di recuperare la chiave
privata o il contenuto del vault personale di quell'utente** — il server
non ha mai posseduto la passphrase né la chiave derivata, solo la chiave
privata già cifrata con essa (vedi `docs/ARCHITETTURA.md`, "zero-knowledge").
Questo è un compromesso deliberato (recuperabilità avrebbe richiesto che il
server potesse decifrare, violando la garanzia centrale del sistema), non
un bug da aggirare.

Cosa si può fare:
- **Vault personale dell'utente**: nulla di crittograficamente recuperabile.
  L'unico percorso è ricominciare: l'utente fa di nuovo l'onboarding
  (nuova coppia di chiavi), perdendo l'accesso a tutto ciò che aveva
  cifrato con la chiave precedente. Se quel contenuto era anche nel vault
  aziendale (chiave condivisa, non legata alla passphrase personale), resta
  accessibile agli altri membri.
- **Vault aziendale**: se l'utente che ha perso la passphrase non era
  l'unico membro, il vault stesso resta leggibile dagli altri membri
  (ciascuno ha una propria chiave privata, indipendente). Il membro che ha
  perso l'accesso andrà semplicemente riabilitato come un membro nuovo
  (il flusso "membri in attesa" della schermata vault aziendale) una volta
  rifatto l'onboarding.
- Se l'utente perso era **l'unico membro aziendale con accesso** e nessun
  altro ha mai sbloccato quel vault: il contenuto del vault aziendale è
  perso allo stesso modo del personale. Per questo motivo, per un vault
  aziendale, conviene assicurarsi che più di un membro lo sblocchi almeno
  una volta.

## Backup e restore

**Cosa salvare**: il database Postgres applicativo (`vaulty`, non il
database `keycloak` separato — vedi sotto) e, separatamente, l'export del
realm Keycloak (utenti/gruppi/configurazione client) se non già gestito da
un IdP esterno con il proprio backup.

```bash
# Dump del database applicativo (contiene SOLO dati cifrati/opachi dal
# punto di vista del contenuto: utenti, vault, elementi cifrati, chiavi
# wrappate, audit log — nessun segreto in chiaro).
docker compose -f deploy/compose.prod.yml --env-file deploy/.env exec postgres \
  pg_dump -U vaulty vaulty > backup-vaulty-$(date +%F).sql

# Dump del database di Keycloak (utenti, gruppi, configurazione del realm).
docker compose -f deploy/compose.prod.yml --env-file deploy/.env exec postgres \
  pg_dump -U vaulty keycloak > backup-keycloak-$(date +%F).sql
```

Anche se il dump del database applicativo "vaulty" finisse nelle mani
sbagliate, non espone alcun contenuto in chiaro (è esattamente la garanzia
zero-knowledge) — resta comunque un dato da proteggere con gli stessi
controlli d'accesso usati per qualunque backup di produzione, perché
espone metadati (chi ha condiviso cosa con chi, quando) che sono comunque
sensibili (vedi `docs/THREAT_MODEL.md` §1).

**Restore**: ripristinare entrambi i dump su un Postgres vuoto prima di
avviare lo stack (`psql -U vaulty vaulty < backup-vaulty-....sql`), poi
`docker compose -f deploy/compose.prod.yml --env-file deploy/.env up -d`.
Le migrazioni Go (`pg.Migrate`) si applicano comunque all'avvio e sono
no-op se lo schema è già alla versione corretta.

**Redis** non necessita di backup: contiene solo sessioni attive e link
temporanei ancora non scaduti — la loro perdita comporta solo che gli
utenti dovranno rifare login e che eventuali link non ancora letti andranno
ricreati, nessuna perdita di dati permanenti.
