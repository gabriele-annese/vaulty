-- 0001_initial.sql — schema iniziale di Vaulty Fase 2 (auth BFF + vault).
--
-- Formato goose: i due marcatori sotto (ognuno da solo sulla propria riga,
-- più avanti in questo file) delimitano le due metà del file: la prima
-- marca l'inizio della parte eseguita quando si applica la migrazione, la
-- seconda quella eseguita quando si fa retrocedere (usato solo in
-- sviluppo/test, mai in produzione in questo progetto — non esiste un
-- comando "rollback" esposto all'operatore, vedi .plan/DECISIONS.md).
--
-- Nota per chi modifica questo file: goose scansiona OGNI riga che inizia
-- con "--" in cerca del proprio marcatore, anche nei commenti descrittivi
-- come questo — una riga che lo citi per esteso più di una volta (come
-- avrebbe fatto questo stesso commento se l'avessimo scritto alla lettera)
-- fa fallire il parsing con "contains multiple annotations". Per questo qui
-- sopra lo descriviamo a parole invece di scriverlo.
--
-- Nota sui tipi: id, vault_id, item_id, user_id ecc. sono tutti "uuid", generati
-- lato database con gen_random_uuid() (estensione pgcrypto). I blob crittografici
-- (public_key, encrypted_private_key, wrapped_key, ciphertext) sono tutti "text":
-- per questo database sono stringhe opache (vedi docs/VAULT_FORMAT.md) — il
-- database non li interpreta mai, si limita a conservarli e restituirli.

-- +goose Up

-- pgcrypto fornisce gen_random_uuid(): è l'unico motivo per cui serve
-- l'estensione, non usiamo nessun'altra sua funzionalità (es. le funzioni di
-- hashing/cifratura di pgcrypto) perché tutta la crittografia del vault vive
-- esclusivamente nel browser, mai nel database (vedi "Principi" in
-- docs/VAULT_FORMAT.md).
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- users: un utente autenticato tramite Keycloak (issuer+subject = identità
-- OIDC). email/display_name/public_key/encrypted_private_key sono nullable
-- perché non sono tutti disponibili nello stesso momento: email/display_name
-- arrivano dal provisioning al primo login, public_key/encrypted_private_key
-- solo quando l'utente genera la propria coppia di chiavi X25519 nel browser
-- (può succedere anche molto più tardi, o mai, vedi internal/vault.UserKeyRepo).
CREATE TABLE users (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    issuer                 text NOT NULL,
    subject                text NOT NULL,
    email                  text,
    display_name           text,
    public_key             text,
    encrypted_private_key  text,
    is_company_member      bool NOT NULL DEFAULT false,
    created_at             timestamptz NOT NULL DEFAULT now(),
    last_login_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (issuer, subject)
);

-- vaults: due "kind" soli, "personal" (uno per utente) e "company" (un
-- singolo vault condiviso per tutta l'azienda, vedi D9 in DECISIONS.md). I due
-- indici UNIQUE parziali sotto codificano esattamente questi due vincoli a
-- livello di database, invece di fidarsi solo della logica applicativa:
--   - vaults_company_singleton: al massimo UNA riga con kind='company' in
--     tutto il database. L'espressione "(true)" è un trucco standard per fare
--     un indice UNIQUE parziale su "non più di una riga che soddisfa la
--     condizione WHERE", quando non c'è una colonna naturale su cui essere
--     unique (non è owner_user_id-specific, è globale).
--   - vaults_personal_per_owner: al massimo un vault "personal" per
--     owner_user_id (un utente non può avere due vault personali).
-- Senza questi vincoli, un bug applicativo o una race condition (due richieste
-- concorrenti di "crea il mio vault personale") potrebbe creare due vault
-- per lo stesso utente, e tutta la logica di internal/vault che assume
-- "un vault personale per utente" diventerebbe silenziosamente scorretta.
CREATE TABLE vaults (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind           text NOT NULL CHECK (kind IN ('personal', 'company')),
    owner_user_id  uuid REFERENCES users(id),
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX vaults_company_singleton ON vaults ((true)) WHERE kind = 'company';
CREATE UNIQUE INDEX vaults_personal_per_owner ON vaults (owner_user_id) WHERE kind = 'personal';

-- vault_members: appartenenza "logica" a un vault (chi ha il permesso di
-- essere nel vault), DISTINTA dall'abilitazione crittografica (chi possiede
-- già una copia della chiave di vault, in vault_member_keys sotto). Un
-- membro può essere stato aggiunto logicamente ma non avere ancora la chiave
-- wrappata (qualcun altro deve ancora farla per lui) — è esattamente il caso
-- descritto in "Rischio accettato" di VAULT_FORMAT.md.
CREATE TABLE vault_members (
    vault_id   uuid NOT NULL REFERENCES vaults(id),
    user_id    uuid NOT NULL REFERENCES users(id),
    added_at   timestamptz NOT NULL DEFAULT now(),
    added_by   uuid REFERENCES users(id),
    PRIMARY KEY (vault_id, user_id)
);

-- vault_key_versions: lo storico delle "epoche" della chiave simmetrica di un
-- vault. Non salviamo mai la chiave stessa qui (il server non la vede mai in
-- chiaro): questa tabella traccia solo QUALI versioni esistono e il loro
-- stato (active = quella corrente in uso; rotating = una rotazione è in corso
-- con questa come nuova versione target, vedi "Rotazione della chiave di
-- vault" in VAULT_FORMAT.md; retired = superata, mantenuta solo per lo
-- storico/audit).
CREATE TABLE vault_key_versions (
    vault_id      uuid NOT NULL REFERENCES vaults(id),
    version       int  NOT NULL,
    status        text NOT NULL CHECK (status IN ('active','rotating','retired')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    created_by    uuid REFERENCES users(id),
    retired_at    timestamptz,
    PRIMARY KEY (vault_id, version)
);

-- Al più UNA versione 'rotating' per vault, imposto a livello di database:
-- senza questo indice parziale, due chiamate concorrenti a
-- startOrContinueRotation (es. due membri che cliccano "rinnova" nello
-- stesso istante, nessuna rotazione ancora in corso) possono entrambe
-- leggere RotatingVersion()==0 PRIMA che l'altra scriva (classica finestra
-- TOCTOU: leggere e poi agire non sono un'unica operazione atomica), e
-- quindi chiamare entrambe StartRotation con successo — StartRotation da
-- sola serializza solo "quale numero di versione" (tramite la chiave
-- primaria), non "ne esiste già una in corso": produrrebbe due versioni
-- 'rotating' simultanee per lo stesso vault, una delle quali resterebbe
-- orfana per sempre (bug confermato con un test di concorrenza reale prima
-- di questa correzione). Questo vincolo rende quella seconda INSERT
-- impossibile: StartRotation la intercetta (violazione 23505 su QUESTO
-- indice, distinta da quella sulla chiave primaria) e la segnala come
-- "rotazione già in corso" invece di propagarla come errore generico.
CREATE UNIQUE INDEX vault_key_versions_one_rotating_per_vault
    ON vault_key_versions (vault_id)
    WHERE status = 'rotating';

-- vault_member_keys: la chiave di vault di una data versione, wrappata
-- (cifrata con ECIES, formato vk1.… — vedi VAULT_FORMAT.md) per un membro
-- specifico. La foreign key composta (vault_id, version) verso
-- vault_key_versions impedisce di salvare una wrapped_key per una versione
-- che non esiste ancora — un errore applicativo che altrimenti passerebbe
-- inosservato finché qualcuno non provasse a leggerla.
CREATE TABLE vault_member_keys (
    vault_id     uuid NOT NULL,
    version      int  NOT NULL,
    user_id      uuid NOT NULL REFERENCES users(id),
    wrapped_key  text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    created_by   uuid REFERENCES users(id),
    PRIMARY KEY (vault_id, version, user_id),
    FOREIGN KEY (vault_id, version) REFERENCES vault_key_versions(vault_id, version)
);

-- vault_items: un elemento cifrato del vault (formato vi1.…). key_version
-- registra CON QUALE versione della chiave di vault è cifrato questo
-- ciphertext in questo momento — fondamentale durante una rotazione, dove
-- elementi diversi dello stesso vault possono trovarsi temporaneamente a
-- versioni diverse (vedi "Rotazione della chiave di vault" in
-- VAULT_FORMAT.md: la rotazione è a stadi, per-elemento).
CREATE TABLE vault_items (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    vault_id      uuid NOT NULL,
    key_version   int  NOT NULL,
    ciphertext    text NOT NULL,
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (vault_id, key_version) REFERENCES vault_key_versions(vault_id, version)
);
-- vault_items_by_vault: serve a "lista tutti gli elementi di questo vault"
-- (la query più comune, GET /api/vault/*/items).
CREATE INDEX vault_items_by_vault ON vault_items(vault_id);
-- vault_items_by_version: serve a "lista gli elementi ancora alla vecchia
-- versione" durante una rotazione (ListByKeyVersion/pending-items) — senza
-- questo indice composto, quella query dovrebbe scansionare tutti gli
-- elementi del vault a ogni passo della rotazione.
CREATE INDEX vault_items_by_version ON vault_items(vault_id, key_version);

-- audit_log: traccia azioni sensibili (chi ha fatto cosa, su cosa, quando).
-- Deliberatamente NON referenzia vault_items/vaults con una foreign key reale
-- (vault_id/item_id sono uuid "nudi", non REFERENCES): un record di audit
-- deve restare leggibile anche se l'elemento o il vault a cui si riferiva è
-- stato cancellato nel frattempo — l'audit trail è una registrazione storica
-- di "cosa è successo", non deve sparire né bloccare la cancellazione di ciò
-- a cui si riferiva. metadata è jsonb per permettere contesto applicativo
-- variabile per tipo di azione, MA mai contenere ciphertext o chiavi (vedi il
-- commento su vault.AuditEvent in internal/vault — campo rispettato anche qui
-- lato schema: non esiste nessuna colonna pensata per materiale segreto).
CREATE TABLE audit_log (
    id              bigserial PRIMARY KEY,
    occurred_at     timestamptz NOT NULL DEFAULT now(),
    actor_user_id   uuid REFERENCES users(id),
    action          text NOT NULL,
    vault_id        uuid,
    item_id         uuid,
    target_user_id  uuid REFERENCES users(id),
    metadata        jsonb
);
-- audit_log_by_vault/by_actor: le due query di consultazione più ovvie per un
-- audit trail ("cosa è successo in questo vault" / "cosa ha fatto questo
-- utente"), entrambe ordinate dal più recente (DESC) perché è quasi sempre
-- quello che interessa prima a chi guarda un log.
CREATE INDEX audit_log_by_vault ON audit_log(vault_id, occurred_at DESC);
CREATE INDEX audit_log_by_actor ON audit_log(actor_user_id, occurred_at DESC);

-- +goose Down

-- Ordine inverso di creazione, per via delle foreign key: non si può droppare
-- una tabella referenziata da un'altra ancora esistente.
DROP TABLE audit_log;
DROP TABLE vault_items;
DROP TABLE vault_member_keys;
DROP TABLE vault_key_versions;
DROP TABLE vault_members;
DROP TABLE vaults;
DROP TABLE users;
