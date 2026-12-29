// Salvataggio nel vault personale di quello che è arrivato da un link condiviso (D41).
//
// Vive qui e non in routes/s/[id] perché tocca tre cose che hanno già un posto preciso: la
// forma del contenuto di un elemento (#lib/api/vault-shared.ts), la cifratura con l'AAD giusta
// (#lib/crypto/vault.ts) e lo stato delle chiavi in memoria (#lib/state/vault-keys.svelte.ts).
import type { BundleEntry } from '#lib/crypto/crypto.ts';
import { encryptItem } from '#lib/crypto/vault.ts';
import { createItemWithRealId, encodeItemContent, type VaultItemContent } from '#lib/api/vault-shared.ts';
import { getPersonalVaultStatus } from '#lib/api/vault-personal.ts';
import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';

const BASE = '/api/vault/personal';

/** Il vault non è sbloccato: chi chiama deve prima passare da unlockWithPassphrase. */
export class VaultLockedError extends Error {
	constructor() {
		super('Il vault non è sbloccato.');
		this.name = 'VaultLockedError';
	}
}

/**
 * Titolo da dare a un testo condiviso. `{t:'text'}` nel formato dei link ha il solo campo `d`
 * (vedi docs/FORMAT.md: aggiungerci un titolo cambierebbe i byte dei test vector e quindi ogni
 * link già creato), mentre un elemento del vault il titolo ce l'ha obbligatorio: lo ricaviamo
 * dalla prima riga non vuota, che è quasi sempre esattamente ciò che una persona scriverebbe.
 */
function titleForText(d: string): string {
	const first = d
		.split('\n')
		.map((l) => l.trim())
		.find((l) => l !== '');
	if (!first) return 'Segreto condiviso';
	return first.length > 60 ? `${first.slice(0, 60)}…` : first;
}

/** Da voce di un link temporaneo a contenuto di un elemento del vault. */
export function toVaultItemContent(entry: BundleEntry): VaultItemContent {
	switch (entry.t) {
		case 'text':
			return { t: 'text', title: titleForText(entry.d), d: entry.d };
		case 'file':
			return { t: 'file', title: entry.n, n: entry.n, m: entry.m, d: entry.d };
		case 'credential':
			return {
				t: 'credential',
				title: entry.title,
				username: entry.username,
				password: entry.password,
				url: entry.url,
				// Come ovunque: la nota entra nel ciphertext solo se c'è davvero.
				note: entry.note === '' ? undefined : entry.note
			};
	}
}

/**
 * Salva nel vault personale le voci arrivate da un link, cifrandole con la chiave del vault di
 * CHI RICEVE — la chiave del link non c'entra nulla con il vault, e non ci entra mai.
 *
 * Ritorna quante voci sono state salvate. Un fallimento a metà lascia salvate le precedenti
 * (sono elementi indipendenti, non una transazione) e rilancia: chi chiama lo dice all'utente,
 * che ha ancora il contenuto sotto gli occhi e può riprovare o copiarlo.
 *
 * @throws VaultLockedError se il vault non è sbloccato
 */
export async function saveToPersonalVault(entries: BundleEntry[]): Promise<number> {
	if (!vaultKeys.isUnlocked || vaultKeys.personalVaultKey === null) throw new VaultLockedError();
	const vaultKey = vaultKeys.personalVaultKey;

	const status = await getPersonalVaultStatus();
	if (status.keyVersion === 0) {
		// Non dovrebbe succedere: unlockWithPassphrase fa il bootstrap della chiave prima di
		// dichiarare sbloccato il vault. Se accade, fermarsi è meglio che inviare elementi con
		// una key_version che il server rifiuterebbe comunque.
		throw new VaultLockedError();
	}

	let saved = 0;
	for (const entry of entries) {
		const bytes = encodeItemContent(toVaultItemContent(entry));
		await createItemWithRealId(BASE, status.keyVersion, (itemId) =>
			encryptItem(bytes, vaultKey, {
				vaultId: status.id,
				itemId,
				keyVersion: status.keyVersion
			})
		);
		saved++;
	}
	return saved;
}
