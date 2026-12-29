# Formato del vault — v1

Questo documento definisce come vengono generate, cifrate e condivise le chiavi e gli
elementi del vault (personale e aziendale). È un documento **separato** da `FORMAT.md`:
usa primitive diverse (crittografia asimmetrica, derivazione da passphrase, wrapping di
chiavi) e un proprio schema di versionamento (`pk1.`/`vk1.`/`vi1.`), indipendente da
`v1.`/`v2.` dei link temporanei. Il browser (TypeScript) deve rispettarlo alla lettera:
se un'implementazione non supera i test vector in fondo, è sbagliata.

A differenza di `FORMAT.md`, qui **non esiste un'implementazione Go**: il server non deve
mai vedere chiavi private né contenuti del vault in chiaro, e non esiste nel progetto un
CLI Go alternativo per il vault (vedi `.plan/DECISIONS.md` D9). Se in futuro nascerà un
CLI Go per il vault, questo documento resta la fonte di verità per scriverlo.

## Perché passphrase diverse non impediscono un vault condiviso

Domanda legittima prima di entrare nei dettagli: se due membri del vault aziendale hanno
passphrase completamente diverse (e devono poterle avere: non esiste né deve esistere una
passphrase "di gruppo"), come fanno a leggere lo stesso contenuto cifrato con la stessa
chiave?

La risposta è che la passphrase non cifra mai, né direttamente né indirettamente, il
contenuto del vault. Sono due chiavi distinte, con ruoli completamente separati:

1. **La chiave privata X25519 di ciascun utente** (`pk1.…`, sezione sotto): è personale,
   cifrata con una chiave derivata dalla SUA passphrase. Serve solo a decifrare, in
   locale nel suo browser, i blob `vk1.…` indirizzati a lui — non serve a nient'altro.
2. **La chiave simmetrica del vault** (AES-256): ce n'è **una sola** per tutto il vault
   (personale o aziendale), generata una volta a caso da chi lo crea — non deriva da
   nessuna passphrase, di nessuno. È questa chiave, identica per ogni membro, che cifra
   davvero gli elementi (`vi1.…`).

Il collegamento fra le due è il "wrapping" descritto nella sezione successiva: la stessa
chiave di vault viene cifrata una volta per ciascun membro, usando la sua chiave
pubblica — un blob `vk1.…` diverso per ognuno, che solo quel membro può aprire con la
propria chiave privata. Il risultato della decifratura, per tutti, è però sempre
identico: la stessa chiave di vault in chiaro. Le passphrase restano un fatto
strettamente personale e possono differire liberamente tra i membri: cambiano solo *come*
ciascuno sblocca la propria chiave privata, mai *quale* chiave cifra il vault.

## Principi

- La cifratura avviene **solo sul client**, esattamente come per i link temporanei.
- Il server riceve e restituisce solo blob opachi (`pk1.…`, `vk1.…`, `vi1.…`) e metadati
  minimi (a chi appartengono, quando sono stati creati, a quale versione di chiave).
- Ogni formato ha un prefisso di versione esplicito.
- **Regola guida sull'AAD**: un dato associato (AAD) fisso basta solo quando la chiave di
  cifratura è univoca per quel singolo blob. Quando più record condividono la stessa
  chiave (gli elementi di un vault condividono la chiave simmetrica del vault), l'AAD deve
  legare il ciphertext al suo contesto esatto (`vault_id`/`item_id`/versione della chiave),
  altrimenti chi ha accesso in scrittura al database (un admin malevolo, un restore di
  backup sbagliato) potrebbe scambiare il ciphertext di due elementi e il client lo
  decifrerebbe "con successo" al posto sbagliato — stessa chiave, tag valido, contenuto
  scambiato senza che nulla lo segnali.

## Primitive crittografiche

| Elemento | Valore | Dove si usa |
|---|---|---|
| Scambio di chiave asimmetrico | X25519 (ECDH su Curve25519), `crypto.subtle` nativo | identità utente, wrapping della chiave di vault |
| Cifratura simmetrica | AES-256-GCM, nonce 12 byte CSPRNG, tag 16 byte | chiave privata cifrata, elementi del vault |
| Derivazione da shared secret ECDH | HKDF-SHA256, `crypto.subtle` nativo (algoritmo `"HKDF"`) | wrapping della chiave di vault |
| KDF da passphrase | Argon2id (RFC 9106), libreria `hash-wasm`, eseguita in un Web Worker | cifratura della chiave privata |
| Codifica | base64url **senza padding** (RFC 4648 §5), identica a `FORMAT.md` | tutti i blob |

**Browser richiesto**: X25519 via `crypto.subtle.generateKey`/`deriveBits` richiede Chrome
133+, Firefox 130+, Safari 17.0+. Vaulty è uno strumento interno per un team di massimo
20 persone invitate dall'admin, non un prodotto pubblico: si richiede un browser aggiornato,
**senza fallback** a P-256 o a una libreria WASM per browser più vecchi (vedi `DECISIONS.md`
D5). Se in futuro emergesse un bisogno reale di supportare browser non aggiornabili, questa
scelta va rivalutata esplicitamente, non aggirata in silenzio.

## Parametri Argon2id

| Parametro | Valore | Motivazione |
|---|---|---|
| Memoria | 65536 KiB (64 MiB) | Il bene protetto è una chiave privata permanente, non una password con rate limiting online: l'unico attacco realistico è offline (database rubato), dove la memoria è il parametro più costoso da parallelizzare su GPU/ASIC |
| Iterazioni | 3 | Sopra il minimo consigliato da OWASP (m=19MiB/t=2): qui non c'è un vincolo di tempo online da rispettare |
| Parallelismo | 1 | `hash-wasm` gira in un singolo Web Worker: `p>1` aumenterebbe solo la memoria richiesta per lane senza sfruttare thread reali |
| Salt | 16 byte CSPRNG, univoco per blob | — |
| Output | 32 byte (chiave AES-256) | — |

Questi valori sono un punto di partenza motivato, **non ancora validati empiricamente**:
vanno verificati per un tempo di sblocco inferiore a 2 secondi su un laptop di fascia
medio-bassa prima di considerarli definitivi. I parametri sono codificati **dentro il blob
stesso** (non in configurazione server-side: il server non esegue mai Argon2id, non vede
mai la passphrase), così un futuro innalzamento di sicurezza non rompe i blob esistenti.

## Identità utente — chiave privata cifrata (`pk1.…`)

Ogni utente genera nel browser, alla prima apertura del vault (non al login), una coppia
di chiavi X25519. La chiave pubblica è salvata in chiaro (non è un segreto: serve ad altri
per cifrare una chiave di vault per lui). La chiave privata viene cifrata con una chiave
derivata dalla passphrase di sblocco dell'utente, e il risultato è un blob opaco salvato
sul server.

Layout dei byte prima della codifica base64url (83 byte totali):

| Campo | Byte | Note |
|---|---|---|
| versione dei parametri Argon2id | 1 | `0x01` |
| memoria (KiB) | 4 | big-endian uint32 |
| iterazioni | 1 | uint8 |
| parallelismo | 1 | uint8 |
| salt Argon2id | 16 | CSPRNG |
| nonce AES-GCM | 12 | CSPRNG |
| ciphertext + tag | 48 | chiave privata X25519 (32 byte) + tag GCM (16 byte) |

```
pk1.<base64url(versione || memoria || iterazioni || parallelismo || salt || nonce || ciphertext || tag)>
```

AAD = ASCII `vaulty/vault/privatekey/v1`. Un AAD fisso è corretto qui: la chiave di
cifratura è derivata da passphrase+salt univoci per ogni utente, quindi è già univoca per
blob (vedi "Regola guida sull'AAD" sopra).

## Wrapping della chiave di vault per un membro (`vk1.…`)

Ogni vault (personale o aziendale) ha una chiave simmetrica AES-256 generata una volta.
Per darne accesso a un membro, quella chiave viene cifrata ("wrappata") con la sua chiave
pubblica, usando un semplice schema ECIES: una coppia di chiavi effimera fresca per ogni
wrap, scambio ECDH col destinatario, derivazione HKDF, cifratura AES-GCM.

Layout dei byte prima della codifica base64url (92 byte totali):

| Campo | Byte | Note |
|---|---|---|
| chiave pubblica effimera del mittente | 32 | fresca per ogni wrap, mai riusata |
| nonce AES-GCM | 12 | CSPRNG |
| ciphertext + tag | 48 | chiave di vault (32 byte) + tag GCM (16 byte) |

```
vk1.<base64url(eph_pub || nonce || ciphertext || tag)>
```

Derivazione:
```
shared  = X25519(eph_priv, dest_pub)
aesKey  = HKDF-SHA256(ikm = shared, salt = eph_pub || dest_pub, info = "vaulty/vault/wrap/v1", length = 32)
```
AAD = ASCII `vaulty/vault/wrap/v1` (ridondante col binding già presente nel salt HKDF,
mantenuto solo per uniformità di lettura con gli altri due formati di questo documento).

Il vault **personale** usa questo stesso schema con un solo destinatario: l'utente stesso.
Non esiste una procedura diversa per "personale" rispetto ad "aziendale con un solo
membro" — stesso codice, stesso formato.

Chi genera questo blob è sempre un client già abilitato crittograficamente: per il vault
personale, l'utente stesso subito dopo aver generato la propria coppia di chiavi; per il
vault aziendale, un membro che ha già una chiave wrappata valida. **Il server non può
generare questo blob**: non possiede né la chiave di vault né alcuna chiave privata.

## Elementi del vault (`vi1.…`)

Stesso schema AES-256-GCM di `FORMAT.md`, con la differenza cruciale che l'AAD lega il
ciphertext al suo contesto esatto (vedi "Regola guida sull'AAD"):

```
vi1.<base64url(nonce(12) || ciphertext || tag(16))>
AAD = "vaulty/vault/item/v1" || 0x00 || vault_id || 0x00 || item_id || 0x00 || key_version (decimale ASCII)
```

Il plaintext (prima della cifratura) è JSON UTF-8, nello stesso spirito di `FORMAT.md`
(serializzazione senza spazi, campi in ordine fisso). Lo schema applicativo esatto dei
campi (tipi di elemento oltre a testo semplice, es. credenziali con più campi) è materia
della Fase 3 (frontend) e non è fissato in questo documento: qui si fissa solo l'involucro
di cifratura, non il contenuto applicativo.

Coerentemente con questo principio, lo schema applicativo è cresciuto dopo la Fase 3
(D34, `.plan/DECISIONS.md`) con `folderId`/`tags` opzionali su un elemento testo/file e
una nuova variante `{t:'folders', tree}` (il registro delle cartelle di un vault — un
elemento come un altro per questo involucro, invisibile come concetto al server); e di
nuovo con D37 (`{t:'credential', title, username, password, url}`, una voce stile
gestore di password — nome utente/password/URL di un sito, cifrati insieme come un
elemento qualunque, nessuna cifratura aggiuntiva sulla password); e ancora con D40, che a
quella variante ha aggiunto una `note` **opzionale** (`{t:'credential', …, note?}`):
serviva all'import CSV, perché ogni browser e ogni gestore di password esporta una colonna
note che senza quel campo si sarebbe persa in silenzio. Nessun cambio di versione (`vi1.`
resta invariato) in nessuno dei tre casi, perché quello che cambia è solo il JSON
applicativo dentro l'involucro, mai l'involucro stesso.

La regola che rende sicura questa crescita è sempre la stessa: **un campo opzionale entra
nel JSON solo se ha davvero un valore**. Una credenziale senza nota produce esattamente gli
stessi byte che produceva prima che la nota esistesse — nessun `note:""` scritto nel
ciphertext — e lo stesso vale per `folderId` e `tags`. È ciò che permette a un client
aggiornato e a uno vecchio di leggere gli stessi elementi senza negoziare nulla.

## Rotazione della chiave di vault

Quando un membro perde l'accesso al vault aziendale (rimosso dal gruppo `/azienda`), la
vecchia chiave simmetrica del vault non è più sicura: quel membro l'ha già vista e
potrebbe averla copiata. Non si può revocare retroattivamente ciò che ha già visto, ma si
deve garantire che i contenuti **futuri** non siano leggibili con la vecchia chiave.

La rotazione è **a stadi, per-elemento, idempotente** — non una singola operazione
monolitica che rischierebbe di lasciare il vault in uno stato inconsistente se il browser
che la esegue si chiude a metà:

1. Si crea una nuova versione della chiave di vault (`key_version` incrementato).
2. Un membro corrente wrappa la nuova chiave per ogni membro rimasto (schema `vk1.…` sopra).
3. Ogni elemento ancora cifrato con la vecchia chiave viene, uno alla volta: decifrato con
   la vecchia chiave (ottenuta unwrappando la propria copia alla vecchia versione),
   ricifrato con la nuova chiave e la nuova AAD (`key_version` aggiornato), salvato.
   Ogni salvataggio è un'operazione atomica su un singolo elemento: non esiste mai uno
   stato intermedio in cui un elemento sia "a metà" tra le due chiavi.
4. Se il browser che ha iniziato la rotazione si chiude prima di finire, **qualunque altro
   membro corrente** può riprendere: basta elencare gli elementi ancora alla vecchia
   versione e continuare da lì. Non serve che sia la stessa persona, non serve un lock
   distribuito per la correttezza (l'operazione è idempotente per costruzione).
5. Quando non restano elementi alla vecchia versione, quella versione viene marcata
   superata; le vecchie copie wrappate restano a scopo di controllo/audit ma non vengono
   più distribuite o usate per cifrare nulla di nuovo.

## Limiti v1

- Le stesse primitive e gli stessi limiti di dimensione per elemento previsti da
  `FORMAT.md` per i link temporanei si applicano a ogni elemento del vault (64 KiB per
  testo semplice, 10 MiB per file).
- Un vault aziendale ha al massimo tanti membri quanti utenti registrati nel sistema
  (`VAULTY_MAX_USERS`, default 20): non c'è bisogno di pensare a scala diversa.

## Rischio accettato: un membro che non esegue il wrap

Il server non può verificare che un blob `vk1.…` sia corretto (è opaco) né può forzare un
membro abilitato a eseguire un wrap per un nuovo membro o per una rotazione. Un membro
che non apre mai più il vault lascia altri membri in attesa di accesso crittografico
(pur avendo già accesso logico). Mitigazione: l'operazione è ripetibile da **qualunque
Amministratore** abilitato, non più da qualunque membro (restringimento deliberato
introdotto insieme ai ruoli, vedi D38 in `.plan/DECISIONS.md` — va di pari passo con
`getMemberPublicKey` diventato admin-only), non solo dal primo che l'ha vista; un audit
log registra chi ha eseguito l'ultimo wrap per ogni membro, utile per capire se serve un
intervento umano.

## Test vector

Valori **fissi solo per i test**. In produzione ogni chiave, salt, nonce e coppia effimera
sono sempre generati da CSPRNG. Lo stesso principio di `FORMAT.md`: se un'implementazione
non riproduce questi vettori esattamente, è sbagliata.

I valori numerici dei vettori (byte di output delle cifrature/derivazioni) vanno generati
eseguendo la procedura sopra con gli input fissi indicati, e vanno scritti in
`web/src/lib/crypto/vault.test.ts` insieme al codice che li produce (nello stesso file,
così resta impossibile che il test e l'implementazione si scostino senza che il test se ne
accorga) — questo documento fissa **la procedura e gli input**, l'implementazione calcola
e congela i byte di output al momento di scriverla.

**Input fissi per il test della chiave privata cifrata (`pk1.…`)**:
```
passphrase:            "corretto cavallo batteria graffetta"
salt Argon2id (hex):    202122232425262728292a2b2c2d2e2f
nonce AES-GCM (hex):    303132333435363738393a3b
chiave privata X25519 (hex, 32 byte): 404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e
parametri Argon2id: memoria=65536 KiB, iterazioni=3, parallelismo=1
```

**Input fissi per il test del wrapping (`vk1.…`)**:
```
chiave effimera del mittente, privata (hex, 32 byte): 606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e
chiave pubblica del destinatario (hex, 32 byte):       808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e
nonce AES-GCM (hex):                                   a0a1a2a3a4a5a6a7a8a9aaab
chiave di vault da wrappare (hex, 32 byte):             c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf
```

**Input fissi per il test di un elemento (`vi1.…`)**:
```
chiave di vault (hex, 32 byte): c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf
nonce AES-GCM (hex):             e0e1e2e3e4e5e6e7e8e9eaeb
vault_id:  "11111111-1111-1111-1111-111111111111"
item_id:   "22222222-2222-2222-2222-222222222222"
key_version: 1
plaintext: {"t":"text","d":"ciao vault"}
```

**Casi negativi che DEVONO fallire** (stesso principio di `FORMAT.md`):
- Un elemento decifrato con l'AAD di un `item_id` diverso da quello con cui è stato
  cifrato → errore di autenticazione (verifica diretta della "Regola guida sull'AAD").
- Un elemento decifrato con la chiave della versione sbagliata → errore di autenticazione.
- Qualunque blob (`pk1.`/`vk1.`/`vi1.`) con un singolo carattere alterato → errore di
  autenticazione.
- Prefisso diverso da quello atteso per ciascun formato → errore "versione non supportata".
- Blob più corto della lunghezza minima prevista per il suo formato → errore "payload non
  valido", rifiutato prima di tentare la decifratura.
