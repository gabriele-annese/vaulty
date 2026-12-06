# Threat model — Sigillo (fase 1: link temporanei)

Versione: 0.1 · Ambito: condivisione di segreti e file tramite link temporanei.
I vault personali e aziendali (fase 2) avranno una sezione dedicata quando verranno progettati.

## 1. Cosa proteggiamo

| Bene | Perché conta |
|---|---|
| Contenuto dei segreti (testo e file) | È il motivo per cui il sistema esiste |
| Chiavi di cifratura nei link | Chi le ha legge il segreto |
| Metadati (chi condivide cosa, quando) | Rivelano informazioni anche senza il contenuto |
| Disponibilità del servizio | Se è giù, la gente torna a incollare password in chat |
| Integrità del codice servito al browser | Il JavaScript è ciò che cifra: se è manomesso, tutto il resto cade |

## 2. Attori

- **Utente che condivide**: autenticato (dalla fase con Keycloak) oppure anonimo in fase 1.
- **Destinatario**: chiunque abbia il link completo.
- **Attaccanti**:
  - esterno su internet (scansione, brute force, abuso del servizio);
  - chi intercetta o trova un link (chat, email, log, cronologia del browser);
  - bot di anteprima (Slack, Teams, client email) che aprono i link automaticamente;
  - chi ottiene il database o un backup;
  - chi compromette il server o la pipeline CI/CD;
  - amministratore curioso (incluso io).

## 3. Confini di fiducia

```
[Browser] ──HTTPS──> [Caddy] ──rete interna──> [Vault API] ──> [Redis / Postgres / MinIO]
```

- Il **browser** è l'unico posto dove esiste il contenuto in chiaro.
- Tutto da Caddy in giù è considerato **non fidato per la riservatezza**: vede solo dati cifrati.
- La **pipeline CI/CD** e il **registry delle immagini** sono fidati per l'integrità: se compromessi, possono distribuire codice malevolo.

## 4. Garanzie

1. Il server non vede mai il contenuto in chiaro né la chiave.
2. Un segreto si legge **una sola volta**, poi viene cancellato.
3. Ogni segreto **scade** comunque (massimo 7 giorni), anche se nessuno lo legge.
4. Un dato cifrato manomesso viene **rifiutato** in decifratura (AES-GCM autenticato).
5. Il server non rivela se un link è scaduto, già letto o mai esistito.

## 5. Non-garanzie (rischi accettati)

- **Chi ha il link completo legge il segreto.** Il link va trattato come il segreto stesso.
- **Server compromesso = JavaScript compromesso.** Chi controlla il server può servire codice che esfiltra le chiavi. Mitigato, non eliminato (vedi T7).
- **Endpoint compromessi**: malware sul PC di mittente o destinatario è fuori dal nostro controllo.
- **Dopo la lettura** il destinatario può copiare il segreto ovunque.

## 6. Minacce e contromisure

| # | Minaccia | Contromisura |
|---|---|---|
| T1 | Furto del database o dei backup | Solo dati cifrati sul server; le chiavi non vengono mai salvate; i dati scadono da soli |
| T2 | Link letto da terzi (chat, log, cronologia) | Lettura singola; scadenza breve di default; chiave nel fragment `#`, che non finisce nei log del server; `Referrer-Policy: no-referrer` |
| T3 | Bot di anteprima che "bruciano" il link | La pagina non legge il segreto al caricamento: serve un click su "Mostra" |
| T4 | Indovinare gli ID dei segreti | 128 bit casuali da CSPRNG; rate limiting per IP; stessa risposta 404 per ogni caso |
| T5 | Intercettazione in rete | Solo HTTPS (TLS automatico con Caddy); HSTS |
| T6 | XSS che ruba le chiavi | CSP rigida (`script-src 'self'`, niente inline, niente CDN); nessun HTML generato dal contenuto dei segreti; dipendenze frontend minime |
| T7 | Server compromesso che serve JS malevolo | Container non-root, read-only, senza capability; immagini firmate (cosign) e scansionate (Trivy); accesso SSH solo con chiave; CLI come alternativa che non scarica codice dal server |
| T8 | Supply chain (dipendenze Go/npm, immagini base) | Versioni bloccate (`go.sum`, `package-lock.json`); `govulncheck`, `npm audit`, Dependabot; immagini base distroless con digest fissato |
| T9 | Abuso del servizio (spam, hosting di malware, DoS) | Limiti di dimensione; rate limiting; in fase 2 creazione solo per utenti autenticati |
| T10 | Race condition sulla lettura singola (due letture simultanee) | Lettura e cancellazione in un'unica operazione atomica (`GETDEL`) |
| T11 | Fuga di dati nei log | Nessun log di body, query string o header `Authorization`; log solo di ID troncati, codici di stato, tempi |
| T12 | File malevoli condivisi | Il file viene sempre scaricato come allegato, mai mostrato inline; `X-Content-Type-Options: nosniff`; il MIME dichiarato non è fidato |
| T13 | Errori crittografici (nonce riusato, chiave debole) | Solo primitive standard (Web Crypto, `crypto/cipher`); chiave e nonce sempre da CSPRNG; test vector condivisi tra TS e Go (vedi `FORMAT.md`) |

## 7. Decisioni aperte

- [ ] In fase 1 la creazione dei link è aperta o richiede login?
- [ ] Scadenza di default: 1 ora o 24 ore?
- [ ] Dove gira in produzione (VPS, provider, regione UE per il GDPR)?
- [ ] Serve una passphrase opzionale per i segreti più sensibili?

## 8. Revisione

Aggiornare questo documento a ogni cambiamento di architettura, formato o hosting,
e comunque prima di aprire il servizio a nuovi utenti.