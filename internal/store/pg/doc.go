// Package pg implementa, sopra PostgreSQL, i repository richiesti dagli altri
// package applicativi di Sigillo (auth.UserRepo e tutte le interfacce *Repo
// di internal/vault). Questo package NON espone nessuna route HTTP: è solo
// persistenza. Chi lo usa (cmd/server, al momento dell'assemblaggio finale)
// costruisce un *pgxpool.Pool con NewPool, applica le migrazioni con Migrate,
// e passa i vari New* ai costruttori di internal/auth e internal/vault.
//
// Principio guida per TUTTO questo package: i valori che il browser cifra
// (public_key, encrypted_private_key, wrapped_key, ciphertext — i formati
// pk1./vk1./vi1. di docs/VAULT_FORMAT.md) sono, da qui, stringhe opache.
// Nessuna funzione qui dentro guarda dentro quelle stringhe, le valida
// crittograficamente o ne assume una struttura: le tratta esattamente come
// tratterebbe un commento testuale qualunque. La crittografia vive solo nel
// browser (vedi "Principi" in VAULT_FORMAT.md) — se in futuro servisse una
// validazione di formato anche qui, sarebbe una scelta architetturale da
// discutere esplicitamente, non qualcosa da aggiungere di nascosto in un
// repository.
package pg
