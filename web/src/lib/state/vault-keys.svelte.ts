// Stato in memoria del vault sbloccato: la chiave privata dell'identità dell'utente e le
// chiavi simmetriche dei vault (personale e, se l'utente è anche membro aziendale,
// azienda) una volta decifrate/unwrappate. CONTRATTO condiviso tra il flusso di sblocco
// (routes/vault/+layout.svelte) e la vista del vault aziendale (Task D, in scrittura in
// parallelo su routes/vault/aziendale/): entrambi leggono e scrivono questi campi, la
// forma esatta della classe non va cambiata senza coordinarsi.
//
// REGOLA NON NEGOZIABILE: nessuno di questi campi va MAI scritto in localStorage,
// sessionStorage, IndexedDB o un cookie — vivono SOLO qui, in uno stato reattivo tenuto in
// memoria dal processo del browser. Un refresh della pagina azzera questa istanza (è un
// nuovo modulo JS caricato da zero) e quindi fa ripartire isUnlocked da false, costringendo
// di nuovo alla passphrase: è una garanzia di sicurezza esplicita del progetto (zero
// chiave privata persistita in chiaro sul dispositivo), non un dettaglio implementativo
// migliorabile con una cache.
class VaultKeysState {
	identityPrivateKey: Uint8Array | null = $state(null);
	identityPublicKey: Uint8Array | null = $state(null);
	personalVaultKey: Uint8Array | null = $state(null);
	companyVaultKey: Uint8Array | null = $state(null);

	get isUnlocked(): boolean {
		return this.identityPrivateKey !== null;
	}

	lock(): void {
		// Azzera i buffer prima di scartarli (difesa in profondità: anche se
		// l'azzeramento non garantisce la rimozione dalla memoria del processo —
		// JS non dà questo controllo — è comunque meglio di niente e costa zero).
		this.identityPrivateKey?.fill(0);
		this.personalVaultKey?.fill(0);
		this.companyVaultKey?.fill(0);
		this.identityPrivateKey = this.identityPublicKey = this.personalVaultKey = this.companyVaultKey = null;
	}
}

export const vaultKeys = new VaultKeysState();
