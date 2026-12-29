# Formato dei segreti — v1

Questo documento definisce come un segreto viene cifrato, salvato e condiviso.
Il browser (TypeScript) e la CLI (Go) devono rispettarlo alla lettera:
se un'implementazione non supera i test vector in fondo, è sbagliata.

## Principi

- La cifratura avviene **solo sul client**. Il server riceve e restituisce byte opachi.
- La chiave **non lascia mai il client** se non nel fragment (`#`) dell'URL, che i browser non inviano al server.
- Ogni formato ha una **versione esplicita**, così potremo cambiarlo senza rompere i link esistenti.

## Primitive crittografiche

| Elemento | Valore |
|---|---|
| Algoritmo | AES-256-GCM |
| Chiave | 32 byte da CSPRNG (`crypto.getRandomValues` / `crypto/rand`) |
| Nonce | 12 byte da CSPRNG, **nuovo per ogni cifratura** |
| Tag di autenticazione | 16 byte, accodato al ciphertext (comportamento standard di Web Crypto e Go) |
| Dati associati (AAD) | stringa ASCII `vaulty/v1` |
| Codifica | base64url **senza padding** (RFC 4648 §5) |

Una chiave viene usata per **un solo segreto**. Il nonce non va mai riusato con la stessa chiave.

## Contenuto in chiaro (prima della cifratura)

Il plaintext è un oggetto JSON in UTF-8, serializzato senza spazi:

```json
{"t":"text","d":"il segreto"}
```

```json
{"t":"file","n":"contratto.pdf","m":"application/pdf","d":"<base64url del file>"}
```

```json
{"t":"credential","title":"Acme","username":"mario","password":"S3gr3t0!","url":"https://acme.example","note":""}
```

```json
{"t":"bundle","items":[{"t":"credential","title":"Acme","username":"mario","password":"S3gr3t0!","url":"https://acme.example","note":""},{"t":"text","d":"ciao"}]}
```

| Campo | Significato |
|---|---|
| `t` | tipo: `text`, `file`, `credential` oppure `bundle` |
| `d` | contenuto (testo, oppure file in base64url) |
| `n` | nome del file (solo per `file`) |
| `m` | MIME type dichiarato (solo per `file`) — **non fidarsi**: lato client si scarica sempre come allegato |
| `title`, `username`, `password`, `url`, `note` | i campi di una credenziale (solo per `credential`) |
| `items` | le voci di una raccolta (solo per `bundle`) |

Nome e tipo del file stanno **dentro** il dato cifrato: il server non li vede.

### `credential` e `bundle` (D41) — l'involucro NON cambia

Sono nati con la condivisione diretta dal vault: condividere una credenziale copiandola a mano
in un campo di testo ne perdeva la struttura, e chi la riceveva non poteva salvarla nel proprio
vault né scaricarla in CSV.

**Resta tutto `v1.`**: stessa AES-256-GCM, stesso nonce, stessa AAD `vaulty/v1`, stesso
involucro. Cambia solo il JSON applicativo che ci sta dentro — esattamente il principio già
applicato a `vi1.` in `VAULT_FORMAT.md` quando è nato il tipo credenziale del vault (D37). Un
client vecchio che incontra un `t` che non conosce lo rifiuta come "contenuto non valido", che è
il comportamento corretto: non c'è nulla che possa mostrare.

Due regole vincolanti:

- **`credential` porta sempre tutti e cinque i campi**, anche vuoti (`note: ""`). A differenza
  del vault — dove `note` è opzionale per restare bit-compatibile con le credenziali salvate
  prima che esistesse — qui non c'è nessuno storico da rispettare (un link vive al massimo sette
  giorni) e un ordine di campi senza rami condizionali è più facile da riprodurre.
- **`bundle` non si annida e non è mai vuoto.** Un `items` contenente un altro `bundle`, o un
  `items` vuoto, va rifiutato: il primo non è previsto dal formato, il secondo è un link che non
  mostrerebbe niente.

**Il titolo di un `text` non viaggia.** `{t:'text'}` ha il solo campo `d`, e aggiungergliene uno
cambierebbe i byte dei test vector già congelati, quindi ogni link mai creato. Un elemento di
testo condiviso dal vault perde il proprio titolo; chi lo salva nel proprio vault ne riceve uno
ricavato dalla prima riga (vedi `web/src/lib/vault/save-to-vault.ts`). Le credenziali il titolo
ce l'hanno, perché fa parte del tipo.

## Payload salvato sul server

```
v1.<base64url(nonce || ciphertext || tag)>
```

Il prefisso `v1.` è in chiaro e serve solo a scegliere il decoder.

## Link condiviso

```
https://<host>/s/<id>#<chiave>
```

- `id`: 16 byte casuali generati dal **server**, in base64url (22 caratteri). Non deve essere indovinabile.
- `chiave`: i 32 byte della chiave in base64url (43 caratteri).

## Record sul server

| Campo | Note |
|---|---|
| `id` | chiave primaria |
| `payload` | stringa `v1.…` |
| `created_at` | timestamp |
| `expires_at` | obbligatorio; massimo 7 giorni |
| `burn_after_read` | booleano, scelto da chi crea il link (default `true`) — vedi sotto |

Chi crea il link decide, al momento della creazione (`POST /api/secrets`, campo opzionale
`burn_after_read` nel body), cosa succede alla prima lettura riuscita:

- **`true` (default, anche se il campo è assente)**: lettura = recupero **e cancellazione
  atomica** (es. uno script Lua `GET`+`DEL` condizionale su Redis — vedi
  `internal/store/redisstore`). Ogni lettura successiva sullo stesso `id` trova il segreto
  già sparito.
- **`false`**: il segreto resta leggibile più volte, finché non scade naturalmente
  (`expires_at`/TTL) — nessuna cancellazione alla lettura. Non è un formato diverso né
  cambia in alcun modo il payload cifrato: è solo una scelta su COME il server tratta lo
  stesso blob opaco `v1.…`, non COSA c'è dentro.

In entrambi i casi, un segreto letto-e-consumato, scaduto o mai esistito restituisce sempre
la **stessa** risposta (`404`), per non rivelare quale dei tre casi si è verificato — questa
garanzia non cambia in base a `burn_after_read`.

## Limiti v1

- Testo: massimo 64 KiB di plaintext.
- File: massimo 10 MiB (configurabile lato server sul payload cifrato).
- File più grandi richiedono cifratura a blocchi (streaming): sarà il formato **v2**.

## Riservato per versioni future

- `v2`: cifratura a blocchi per file grandi.
- Passphrase opzionale aggiuntiva (chiave derivata con Argon2id e combinata con quella del link).

Il formato del **vault** (identità utente, chiavi di vault, rotazione) è documentato
separatamente in `VAULT_FORMAT.md`: usa primitive diverse (X25519, Argon2id) e non è una
versione di questo formato.

## Test vector

Valori **fissi solo per i test**. In produzione chiave e nonce sono sempre casuali.

```
chiave (hex):   000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f
chiave (b64url): AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8
nonce (hex):    000102030405060708090a0b
AAD:            vaulty/v1
```

**Vettore 1**

```
plaintext: {"t":"text","d":"ciao"}
payload:   v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6G17lWfWSL-749AtRfqvA4u-PTSHHyh
```

**Vettore 2**

```
plaintext: {"t":"text","d":"password: S3gr3t0!"}
payload:   v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6Gm5keDDDAOXF3F1i4OcoF1II_e0saw2oymYcrbITfDbPAx6R8
```

**Vettore 3** (credenziale, D41)

```
plaintext: {"t":"credential","title":"Acme","username":"mario","password":"S3gr3t0!","url":"https://acme.example","note":""}
payload:   v1.AAECAwQFBgcICQoLPCCiOf_HoWnoJfLlxYAZAaH6pUCZDzMZGl3HxH4EZZAtMtuPyrN8-RnBXdeq6klKhzZCoXimwqlM4EVrfMHPzKMPoQjgpRZAPniIG53jLNIa4r0WBhBpR9Kc_aEd3tz1qpUpisFj5Djwc0rXak8DXcdrQpRes0vMiU1IWBxSqpGW
```

**Vettore 4** (raccolta, D41)

```
plaintext: {"t":"bundle","items":[{"t":"credential","title":"Acme","username":"mario","password":"S3gr3t0!","url":"https://acme.example","note":""},{"t":"text","d":"ciao"}]}
payload:   v1.AAECAwQFBgcICQoLPCCiOf_HoG7jJfvuk8VaBPez6kfSQQQHGhPHvz8KctdldcCIxqB-uliGC4T8600a1Hsh7jezgfYd4ll8ao2Ug5Ue_Fi-sFQIc3aGTJ_ufZtP5bsGVFlxO86a7P8MwJiv59oslMhj8jj2aErCO08OUNsED87NoF37II87qKDKTGDUJmXkjvXpLiSaatUf4G62U4yXFxkz92i2fYsem73Lk87qZ0544IxsUOjcazNuFgk8TA
```

I vettori 3 e 4 sono verificati su entrambe le implementazioni, e la prova che l'involucro non
è cambiato: `internal/cryptofmt/formatvector_test.go` li riproduce byte per byte con lo stesso
identico codice AES-GCM usato per i vettori 1 e 2.

**Casi negativi (la decifratura DEVE fallire)**

- Vettore 1 con AAD `vaulty/v2` → errore di autenticazione.
- Vettore 1 con un solo carattere del payload modificato → errore di autenticazione.
- Payload con prefisso diverso da `v1.` → errore "versione non supportata".
- Payload più corto di 12 + 16 byte dopo la decodifica → errore "payload non valido".
- `{"t":"bundle","items":[]}` → errore "contenuto non valido" (raccolta vuota).
- Una raccolta che contiene un'altra raccolta → errore "contenuto non valido" (niente annidamento).
- Una `credential` a cui manca un campo, o con un campo di tipo sbagliato → errore "contenuto non valido".
- Una raccolta con anche una sola voce non valida → errore "contenuto non valido" (mai scartare
  la voce rotta e mostrare le altre: il contenuto non è ciò che diceva di essere).