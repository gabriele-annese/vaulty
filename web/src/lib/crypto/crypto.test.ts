import { describe, expect, it } from 'vitest';
import {
	b64urlDecode,
	b64urlEncode,
	decrypt,
	DecryptionError,
	encrypt,
	encryptWithNonce,
	exportKey,
	generateKey,
	importKey,
	InvalidPayloadError,
	UnsupportedVersionError,
	type Plain
} from './crypto';

// Test vector da docs/FORMAT.md
const KEY_B64 = 'AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8';
const NONCE = Uint8Array.from({ length: 12 }, (_, i) => i);
const VECTORS: { plain: Plain; payload: string }[] = [
	{
		plain: { t: 'text', d: 'ciao' },
		payload: 'v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6G17lWfWSL-Mj7v3eui4ltn7BHH2Hdo'
	},
	{
		plain: { t: 'text', d: 'password: S3gr3t0!' },
		payload:
			'v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6Gm5keDDDAOXF3F1i4OcoF1II_e0vEzgdha40INk5-2qK8bfEU'
	}
];

describe('test vector (FORMAT.md)', () => {
	const key = importKey(KEY_B64);

	it.each(VECTORS)('cifra $plain.d come da specifica', async ({ plain, payload }) => {
		expect(await encryptWithNonce(plain, key, NONCE)).toBe(payload);
	});

	it.each(VECTORS)('decifra $plain.d come da specifica', async ({ plain, payload }) => {
		expect(await decrypt(payload, key)).toEqual(plain);
	});
});

describe('casi negativi', () => {
	const key = importKey(KEY_B64);
	const payload = VECTORS[0].payload;

	it('rifiuta un payload manomesso', async () => {
		const i = payload.length - 5;
		const flipped = payload[i] === 'A' ? 'B' : 'A';
		const tampered = payload.slice(0, i) + flipped + payload.slice(i + 1);
		await expect(decrypt(tampered, key)).rejects.toBeInstanceOf(DecryptionError);
	});

	it('rifiuta una chiave sbagliata', async () => {
		await expect(decrypt(payload, generateKey())).rejects.toBeInstanceOf(DecryptionError);
	});

	it('rifiuta una versione sconosciuta', async () => {
		await expect(decrypt('v2.' + payload.slice(3), key)).rejects.toBeInstanceOf(
			UnsupportedVersionError
		);
	});

	it('rifiuta un payload troppo corto', async () => {
		await expect(decrypt('v1.AAAA', key)).rejects.toBeInstanceOf(InvalidPayloadError);
	});

	it('rifiuta base64url non valido', async () => {
		await expect(decrypt('v1.ab+c/d==', key)).rejects.toBeInstanceOf(InvalidPayloadError);
	});

	it('rifiuta chiavi di lunghezza errata', () => {
		expect(() => importKey('AAAA')).toThrow(InvalidPayloadError);
	});
});

describe('uso normale', () => {
	it('andata e ritorno con chiave casuale', async () => {
		const key = generateKey();
		const plain: Plain = { t: 'text', d: 'àèìòù € 🔐' };
		expect(await decrypt(await encrypt(plain, key), importKey(exportKey(key)))).toEqual(plain);
	});

	it('andata e ritorno di un file', async () => {
		const key = generateKey();
		const plain: Plain = {
			t: 'file',
			n: 'contratto.pdf',
			m: 'application/pdf',
			d: b64urlEncode(new Uint8Array([1, 2, 3, 255]))
		};
		const out = await decrypt(await encrypt(plain, key), key);
		expect(out).toEqual(plain);
		expect(out.t === 'file' && b64urlDecode(out.d)).toEqual(new Uint8Array([1, 2, 3, 255]));
	});

	it('due cifrature dello stesso testo danno payload diversi (nonce casuale)', async () => {
		const key = generateKey();
		const plain: Plain = { t: 'text', d: 'uguale' };
		expect(await encrypt(plain, key)).not.toBe(await encrypt(plain, key));
	});

	it('la chiave esportata ha 43 caratteri', () => {
		expect(exportKey(generateKey())).toHaveLength(43);
	});
});