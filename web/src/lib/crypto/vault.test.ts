import { describe, expect, it } from 'vitest';
import { b64urlDecode, DecryptionError, InvalidPayloadError, UnsupportedVersionError } from './crypto';
import {
	decryptItem,
	decryptPrivateKey,
	encryptItem,
	encryptItemWithNonce,
	encryptPrivateKey,
	encryptPrivateKeyWithParams,
	generateIdentityKeyPair,
	type ItemContext,
	unwrapVaultKey,
	wrapVaultKey,
	wrapVaultKeyWithEphemeral
} from './vault';

// Converte una stringa hex in Uint8Array, per leggere comodamente gli input fissi di
// docs/VAULT_FORMAT.md (lì sono scritti in hex, non in base64url).
function fromHex(hex: string): Uint8Array {
	if (hex.length % 2 !== 0) throw new Error('hex di lunghezza dispari');
	const out = new Uint8Array(hex.length / 2);
	for (let i = 0; i < out.length; i++) out[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
	return out;
}

// ---------------------------------------------------------------------------------------
// NOTA SUI TEST VECTOR — correzione di un errore in docs/VAULT_FORMAT.md
//
// I tre valori hex etichettati come "32 byte" per chiavi X25519 nella sezione "Test vector"
// del documento (chiave privata dell'identità, chiave effimera del mittente, chiave pubblica
// del destinatario) sono in realtà lunghi 62 caratteri hex = 31 byte, non 64/32: la sequenza
// di byte consecutivi che li genera (0x40..0x5e, 0x60..0x7e, 0x80..0x9e) si interrompe un
// byte prima del previsto. Il pattern delle altre costanti del documento (es. la chiave di
// vault, correttamente 0xc0..0xdf = 32 byte) rende evidente l'intento: ogni costante è una
// sequenza di 32 byte consecutivi. Qui si completa quindi la sequenza con il byte successivo
// ovvio (0x5f, 0x7f, 0x9f) invece di bloccarsi sull'ambiguità — un X25519 con chiavi da 31
// byte non è nemmeno rappresentabile (crypto.subtle le rifiuterebbe), quindi non c'è una
// lettura alternativa plausibile del documento.
const PRIVATE_IDENTITY_KEY = fromHex(
	'404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f'
);
const EPHEMERAL_PRIVATE_KEY = fromHex(
	'606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f'
);
const DEST_PUBLIC_KEY = fromHex(
	'808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9f'
);

const PASSPHRASE = 'corretto cavallo batteria graffetta';
const PK1_SALT = fromHex('202122232425262728292a2b2c2d2e2f');
const PK1_NONCE = fromHex('303132333435363738393a3b');

const VK1_NONCE = fromHex('a0a1a2a3a4a5a6a7a8a9aaab');
const VAULT_KEY = fromHex('c0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf');

const VI1_NONCE = fromHex('e0e1e2e3e4e5e6e7e8e9eaeb');
const VAULT_ID = '11111111-1111-1111-1111-111111111111';
const ITEM_ID = '22222222-2222-2222-2222-222222222222';
const KEY_VERSION = 1;
const ITEM_PLAINTEXT = new TextEncoder().encode('{"t":"text","d":"ciao vault"}');
const ITEM_CTX: ItemContext = { vaultId: VAULT_ID, itemId: ITEM_ID, keyVersion: KEY_VERSION };

// Byte di output congelati eseguendo DAVVERO il codice di vault.ts con gli input fissi sopra
// (procedura identica a quella con cui crypto.test.ts ha congelato i vettori di FORMAT.md):
// non sono stati scritti a mano.
const PK1_VECTOR =
	'pk1.AQABAAADASAhIiMkJSYnKCkqKywtLi8wMTIzNDU2Nzg5OjuNRwC7uvkvDcdTNSIrlIwF7oZfca69tNrtXwCU7o7U4BGQtj_zGaQHBbe0j2-V7v4';
const VK1_VECTOR =
	'vk1.Z13VdO13iTELPS52gfN5C0ZsdzsVIf7PNld5WDcepS-goaKjpKWmp6ipqqsuQnsG3Tt8FvrVNdIoGxqr2OW12p8JNroovUyHnkwC04GYQHMYkKoEXaONSyY0oig';
const VI1_VECTOR =
	'vi1.4OHi4-Tl5ufo6err1VfqEXKIUwMwdjCg4JptXDCXx-XB1lA8crednREM7ok3_sBh2paUlB0EUTWt';

describe('test vector (VAULT_FORMAT.md)', () => {
	it('cifra la chiave privata (pk1) come da specifica', async () => {
		const out = await encryptPrivateKeyWithParams(
			PRIVATE_IDENTITY_KEY,
			PASSPHRASE,
			PK1_SALT,
			PK1_NONCE
		);
		expect(out).toBe(PK1_VECTOR);
	});

	it('decifra pk1 come da specifica', async () => {
		const out = await decryptPrivateKey(PK1_VECTOR, PASSPHRASE);
		expect(out).toEqual(PRIVATE_IDENTITY_KEY);
	});

	it('il blob pk1 ha i 83 byte previsti dal layout', () => {
		const raw = b64urlDecode(PK1_VECTOR.slice('pk1.'.length));
		expect(raw.length).toBe(83);
	});

	it('wrappa la chiave di vault (vk1) come da specifica', async () => {
		const out = await wrapVaultKeyWithEphemeral(
			VAULT_KEY,
			DEST_PUBLIC_KEY,
			EPHEMERAL_PRIVATE_KEY,
			VK1_NONCE
		);
		expect(out).toBe(VK1_VECTOR);
	});

	it('il blob vk1 ha i 92 byte previsti dal layout', () => {
		const raw = b64urlDecode(VK1_VECTOR.slice('vk1.'.length));
		expect(raw.length).toBe(92);
	});

	it('cifra un elemento (vi1) come da specifica', async () => {
		const out = await encryptItemWithNonce(ITEM_PLAINTEXT, VAULT_KEY, ITEM_CTX, VI1_NONCE);
		expect(out).toBe(VI1_VECTOR);
	});

	it('decifra vi1 come da specifica', async () => {
		const out = await decryptItem(VI1_VECTOR, VAULT_KEY, ITEM_CTX);
		expect(out).toEqual(ITEM_PLAINTEXT);
	});
});

describe('uso normale', () => {
	it('andata e ritorno della chiave privata con passphrase casuale', async () => {
		const { privateKey } = await generateIdentityKeyPair();
		const passphrase = 'una passphrase scelta a caso per il test, non per produzione';
		const blob = await encryptPrivateKey(privateKey, passphrase);
		const recovered = await decryptPrivateKey(blob, passphrase);
		expect(recovered).toEqual(privateKey);
	});

	it('due cifrature della stessa chiave privata danno blob diversi (salt e nonce casuali)', async () => {
		const { privateKey } = await generateIdentityKeyPair();
		const a = await encryptPrivateKey(privateKey, 'stessa passphrase');
		const b = await encryptPrivateKey(privateKey, 'stessa passphrase');
		expect(a).not.toBe(b);
	});

	it('andata e ritorno del wrapping tra due identità casuali', async () => {
		const sender = await generateIdentityKeyPair();
		const dest = await generateIdentityKeyPair();
		const vaultKey = crypto.getRandomValues(new Uint8Array(32));

		const blob = await wrapVaultKey(vaultKey, dest.publicKey);
		const recovered = await unwrapVaultKey(blob, dest.privateKey);
		expect(recovered).toEqual(vaultKey);

		// il mittente non può unwrappare ciò che ha wrappato per qualcun altro: non possiede
		// la chiave privata del destinatario, solo quella pubblica usata per cifrare.
		await expect(unwrapVaultKey(blob, sender.privateKey)).rejects.toBeInstanceOf(DecryptionError);
	});

	it('il vault personale è solo un wrap con un unico destinatario: se stesso', async () => {
		// VAULT_FORMAT.md: "Non esiste una procedura diversa per personale rispetto ad
		// aziendale con un solo membro — stesso codice, stesso formato." Verifichiamo che
		// wrappare per la propria stessa chiave pubblica e poi unwrappare con la propria
		// chiave privata funzioni esattamente come per un destinatario qualsiasi.
		const self = await generateIdentityKeyPair();
		const vaultKey = crypto.getRandomValues(new Uint8Array(32));
		const blob = await wrapVaultKey(vaultKey, self.publicKey);
		expect(await unwrapVaultKey(blob, self.privateKey)).toEqual(vaultKey);
	});

	it('andata e ritorno di un elemento del vault', async () => {
		const vaultKey = crypto.getRandomValues(new Uint8Array(32));
		const ctx: ItemContext = { vaultId: 'v-1', itemId: 'i-1', keyVersion: 1 };
		const plaintext = new TextEncoder().encode(JSON.stringify({ t: 'text', d: 'segreto' }));

		const blob = await encryptItem(plaintext, vaultKey, ctx);
		const recovered = await decryptItem(blob, vaultKey, ctx);
		expect(recovered).toEqual(plaintext);
	});

	it('due cifrature dello stesso elemento danno payload diversi (nonce casuale)', async () => {
		const vaultKey = crypto.getRandomValues(new Uint8Array(32));
		const ctx: ItemContext = { vaultId: 'v-1', itemId: 'i-1', keyVersion: 1 };
		const plaintext = new TextEncoder().encode('uguale');
		const a = await encryptItem(plaintext, vaultKey, ctx);
		const b = await encryptItem(plaintext, vaultKey, ctx);
		expect(a).not.toBe(b);
	});
});

describe('casi negativi', () => {
	describe('AAD degli elementi lega il ciphertext al suo contesto esatto', () => {
		it('rifiuta la decifratura con un item_id diverso da quello di cifratura', async () => {
			// Verifica diretta della "Regola guida sull'AAD" di VAULT_FORMAT.md: due elementi
			// che condividono la stessa chiave di vault non devono poter essere scambiati.
			const otherCtx: ItemContext = { ...ITEM_CTX, itemId: '33333333-3333-3333-3333-333333333333' };
			await expect(decryptItem(VI1_VECTOR, VAULT_KEY, otherCtx)).rejects.toBeInstanceOf(
				DecryptionError
			);
		});

		it('rifiuta la decifratura con un vault_id diverso da quello di cifratura', async () => {
			const otherCtx: ItemContext = { ...ITEM_CTX, vaultId: '99999999-9999-9999-9999-999999999999' };
			await expect(decryptItem(VI1_VECTOR, VAULT_KEY, otherCtx)).rejects.toBeInstanceOf(
				DecryptionError
			);
		});

		it('rifiuta la decifratura con la versione di chiave sbagliata', async () => {
			const otherCtx: ItemContext = { ...ITEM_CTX, keyVersion: 2 };
			await expect(decryptItem(VI1_VECTOR, VAULT_KEY, otherCtx)).rejects.toBeInstanceOf(
				DecryptionError
			);
		});
	});

	describe('un singolo carattere alterato rende ogni blob irriconoscibile', () => {
		function flipOneChar(payload: string): string {
			const i = payload.length - 5;
			const flipped = payload[i] === 'A' ? 'B' : 'A';
			return payload.slice(0, i) + flipped + payload.slice(i + 1);
		}

		it('pk1 manomesso', async () => {
			await expect(decryptPrivateKey(flipOneChar(PK1_VECTOR), PASSPHRASE)).rejects.toBeInstanceOf(
				DecryptionError
			);
		});

		it('vk1 manomesso', async () => {
			await expect(unwrapVaultKey(flipOneChar(VK1_VECTOR), PRIVATE_IDENTITY_KEY)).rejects.toBeInstanceOf(
				DecryptionError
			);
		});

		it('vi1 manomesso', async () => {
			await expect(decryptItem(flipOneChar(VI1_VECTOR), VAULT_KEY, ITEM_CTX)).rejects.toBeInstanceOf(
				DecryptionError
			);
		});
	});

	describe('prefisso di versione sconosciuto', () => {
		it('pk1 con prefisso sbagliato', async () => {
			await expect(
				decryptPrivateKey('pk2.' + PK1_VECTOR.slice('pk1.'.length), PASSPHRASE)
			).rejects.toBeInstanceOf(UnsupportedVersionError);
		});

		it('vk1 con prefisso sbagliato', async () => {
			await expect(
				unwrapVaultKey('vk2.' + VK1_VECTOR.slice('vk1.'.length), PRIVATE_IDENTITY_KEY)
			).rejects.toBeInstanceOf(UnsupportedVersionError);
		});

		it('vi1 con prefisso sbagliato', async () => {
			await expect(
				decryptItem('vi2.' + VI1_VECTOR.slice('vi1.'.length), VAULT_KEY, ITEM_CTX)
			).rejects.toBeInstanceOf(UnsupportedVersionError);
		});
	});

	describe('blob più corto del minimo previsto: rifiutato prima di tentare la decifratura', () => {
		it('pk1 troppo corto', async () => {
			await expect(decryptPrivateKey('pk1.AAAA', PASSPHRASE)).rejects.toBeInstanceOf(
				InvalidPayloadError
			);
		});

		it('vk1 troppo corto', async () => {
			await expect(unwrapVaultKey('vk1.AAAA', PRIVATE_IDENTITY_KEY)).rejects.toBeInstanceOf(
				InvalidPayloadError
			);
		});

		it('vi1 troppo corto', async () => {
			await expect(decryptItem('vi1.AAAA', VAULT_KEY, ITEM_CTX)).rejects.toBeInstanceOf(
				InvalidPayloadError
			);
		});
	});

	it('rifiuta una passphrase sbagliata nella decifratura della chiave privata', async () => {
		// Deve fallire in modo esplicito (tag GCM non valido), mai restituire byte spazzatura
		// silenziosamente: una passphrase sbagliata deriva una chiave AES diversa da quella
		// usata in cifratura.
		await expect(decryptPrivateKey(PK1_VECTOR, 'passphrase sbagliata')).rejects.toBeInstanceOf(
			DecryptionError
		);
	});

	it('rifiuta una chiave di vault errata nella decifratura di un elemento', async () => {
		const wrongKey = crypto.getRandomValues(new Uint8Array(32));
		await expect(decryptItem(VI1_VECTOR, wrongKey, ITEM_CTX)).rejects.toBeInstanceOf(
			DecryptionError
		);
	});

	it('rifiuta una chiave privata errata nello unwrap', async () => {
		const wrongIdentity = await generateIdentityKeyPair();
		await expect(unwrapVaultKey(VK1_VECTOR, wrongIdentity.privateKey)).rejects.toBeInstanceOf(
			DecryptionError
		);
	});
});
