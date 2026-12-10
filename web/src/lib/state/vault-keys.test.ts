import { describe, expect, it } from 'vitest';
import { vaultKeys } from './vault-keys.svelte';

// vaultKeys è un singleton: ogni test deve ripartire da uno stato pulito, altrimenti
// l'ordine di esecuzione dei test influenzerebbe il risultato.
function reset() {
	vaultKeys.lock();
}

describe('VaultKeysState', () => {
	it('isUnlocked è false appena creato (nessuna passphrase inserita, nessun refresh ancora avvenuto)', () => {
		reset();
		expect(vaultKeys.isUnlocked).toBe(false);
	});

	it('isUnlocked diventa true SOLO impostando identityPrivateKey', () => {
		reset();
		vaultKeys.identityPublicKey = new Uint8Array(32).fill(1);
		expect(vaultKeys.isUnlocked).toBe(false);

		vaultKeys.identityPrivateKey = new Uint8Array(32).fill(2);
		expect(vaultKeys.isUnlocked).toBe(true);
	});

	it('lock() azzera tutti i buffer prima di scartarli e riporta isUnlocked a false', () => {
		reset();
		const identityPrivateKey = new Uint8Array(32).fill(1);
		const personalVaultKey = new Uint8Array(32).fill(2);
		const companyVaultKey = new Uint8Array(32).fill(3);

		vaultKeys.identityPrivateKey = identityPrivateKey;
		vaultKeys.identityPublicKey = new Uint8Array(32).fill(4);
		vaultKeys.personalVaultKey = personalVaultKey;
		vaultKeys.companyVaultKey = companyVaultKey;

		vaultKeys.lock();

		expect(vaultKeys.isUnlocked).toBe(false);
		expect(vaultKeys.identityPrivateKey).toBeNull();
		expect(vaultKeys.identityPublicKey).toBeNull();
		expect(vaultKeys.personalVaultKey).toBeNull();
		expect(vaultKeys.companyVaultKey).toBeNull();

		// I buffer ORIGINALI (le variabili locali qui sopra, non solo i campi dello stato)
		// devono essere stati azzerati in-place: è la garanzia di "difesa in profondità" del
		// commento su lock() — non basta che lo stato punti altrove, i byte vecchi non
		// devono restare leggibili nel buffer che qualcun altro potrebbe ancora referenziare.
		expect(Array.from(identityPrivateKey)).toEqual(new Array(32).fill(0));
		expect(Array.from(personalVaultKey)).toEqual(new Array(32).fill(0));
		expect(Array.from(companyVaultKey)).toEqual(new Array(32).fill(0));
	});

	it('lock() non lancia se i campi sono già null', () => {
		reset();
		expect(() => vaultKeys.lock()).not.toThrow();
	});
});
