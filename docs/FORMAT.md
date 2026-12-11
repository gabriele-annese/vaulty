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

| Campo | Significato |
|---|---|
| `t` | tipo: `text` oppure `file` |
| `d` | contenuto (testo, oppure file in base64url) |
| `n` | nome del file (solo per `file`) |
| `m` | MIME type dichiarato (solo per `file`) — **non fidarsi**: lato client si scarica sempre come allegato |

Nome e tipo del file stanno **dentro** il dato cifrato: il server non li vede.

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

**Casi negativi (la decifratura DEVE fallire)**

- Vettore 1 con AAD `vaulty/v2` → errore di autenticazione.
- Vettore 1 con un solo carattere del payload modificato → errore di autenticazione.
- Payload con prefisso diverso da `v1.` → errore "versione non supportata".
- Payload più corto di 12 + 16 byte dopo la decodifica → errore "payload non valido".