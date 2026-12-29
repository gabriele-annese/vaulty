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
		payload: 'v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6G17lWfWSL-749AtRfqvA4u-PTSHHyh'
	},
	{
		plain: { t: 'text', d: 'password: S3gr3t0!' },
		payload:
			'v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6Gm5keDDDAOXF3F1i4OcoF1II_e0saw2oymYcrbITfDbPAx6R8'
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
// --- D41: credenziali e raccolte dentro un link temporaneo --------------------------
//
// Stessa chiave e stesso nonce fissi dei vettori qui sopra (docs/FORMAT.md): se
// un'implementazione non riproduce questi byte, è sbagliata. L'involucro `v1.` non è
// cambiato — è cambiato solo il JSON applicativo dentro.
const VECTORS_D41: { nome: string; plain: Plain; payload: string }[] = [
	{
		nome: 'credenziale',
		plain: {
			t: 'credential',
			title: 'Acme',
			username: 'mario',
			password: 'S3gr3t0!',
			url: 'https://acme.example',
			note: ''
		},
		payload:
			'v1.AAECAwQFBgcICQoLPCCiOf_HoWnoJfLlxYAZAaH6pUCZDzMZGl3HxH4EZZAtMtuPyrN8-RnBXdeq6klKhzZCoXimwqlM4EVrfMHPzKMPoQjgpRZAPniIG53jLNIa4r0WBhBpR9Kc_aEd3tz1qpUpisFj5Djwc0rXak8DXcdrQpRes0vMiU1IWBxSqpGW'
	},
	{
		nome: 'raccolta di due voci',
		plain: {
			t: 'bundle',
			items: [
				{
					t: 'credential',
					title: 'Acme',
					username: 'mario',
					password: 'S3gr3t0!',
					url: 'https://acme.example',
					note: ''
				},
				{ t: 'text', d: 'ciao' }
			]
		},
		payload:
			'v1.AAECAwQFBgcICQoLPCCiOf_HoG7jJfvuk8VaBPez6kfSQQQHGhPHvz8KctdldcCIxqB-uliGC4T8600a1Hsh7jezgfYd4ll8ao2Ug5Ue_Fi-sFQIc3aGTJ_ufZtP5bsGVFlxO86a7P8MwJiv59oslMhj8jj2aErCO08OUNsED87NoF37II87qKDKTGDUJmXkjvXpLiSaatUf4G62U4yXFxkz92i2fYsem73Lk87qZ0544IxsUOjcazNuFgk8TA'
	}
];

describe('test vector delle nuove varianti (FORMAT.md)', () => {
	const key = importKey(KEY_B64);

	it.each(VECTORS_D41)('cifra $nome come da specifica', async ({ plain, payload }) => {
		expect(await encryptWithNonce(plain, key, NONCE)).toBe(payload);
	});

	it.each(VECTORS_D41)('decifra $nome come da specifica', async ({ plain, payload }) => {
		expect(await decrypt(payload, key)).toEqual(plain);
	});
});

describe('credenziali e raccolte: giro completo e casi negativi', () => {
	const key = importKey(KEY_B64);

	it('fa il giro completo di una credenziale con tutti i campi pieni', async () => {
		const plain: Plain = {
			t: 'credential',
			title: 'Posta',
			username: 'mario@esempio.it',
			password: 'p a s s',
			url: 'https://esempio.it/login?a=1&b=2',
			note: 'prima riga\nseconda riga'
		};
		expect(await decrypt(await encrypt(plain, key), key)).toEqual(plain);
	});

	it('fa il giro completo di una raccolta mista', async () => {
		const plain: Plain = {
			t: 'bundle',
			items: [
				{ t: 'text', d: 'un appunto' },
				{ t: 'file', n: 'a.pdf', m: 'application/pdf', d: 'AAEC' },
				{ t: 'credential', title: 'Acme', username: '', password: 'p', url: '', note: '' }
			]
		};
		expect(await decrypt(await encrypt(plain, key), key)).toEqual(plain);
	});

	it('rifiuta una raccolta vuota: un link che non mostrerebbe niente', async () => {
		const payload = await encrypt({ t: 'bundle', items: [] } as Plain, key);
		await expect(decrypt(payload, key)).rejects.toThrow(InvalidPayloadError);
	});

	it('rifiuta una raccolta annidata: il formato non la prevede', async () => {
		// Costruita a mano: i tipi non permettono di annidarla, ma un client diverso o un
		// payload manomesso sì — e la decifratura riesce comunque (il tag è valido), quindi
		// deve essere la validazione dello schema a fermarla.
		const nidificata = { t: 'bundle', items: [{ t: 'bundle', items: [{ t: 'text', d: 'x' }] }] };
		const payload = await encryptWithNonce(nidificata as unknown as Plain, key, NONCE);
		await expect(decrypt(payload, key)).rejects.toThrow(InvalidPayloadError);
	});

	it('rifiuta una credenziale a cui manca un campo', async () => {
		const senzaNota = { t: 'credential', title: 'x', username: 'u', password: 'p', url: '' };
		const payload = await encryptWithNonce(senzaNota as unknown as Plain, key, NONCE);
		await expect(decrypt(payload, key)).rejects.toThrow(InvalidPayloadError);
	});

	it('rifiuta una credenziale con un campo del tipo sbagliato', async () => {
		const rotta = { t: 'credential', title: 'x', username: 'u', password: 42, url: '', note: '' };
		const payload = await encryptWithNonce(rotta as unknown as Plain, key, NONCE);
		await expect(decrypt(payload, key)).rejects.toThrow(InvalidPayloadError);
	});

	it('rifiuta una raccolta con anche una sola voce non valida', async () => {
		const mista = { t: 'bundle', items: [{ t: 'text', d: 'ok' }, { t: 'text' }] };
		const payload = await encryptWithNonce(mista as unknown as Plain, key, NONCE);
		await expect(decrypt(payload, key)).rejects.toThrow(InvalidPayloadError);
	});

	it('i campi restano nell’ordine fisso della specifica', async () => {
		// L'ordine è un contratto (altre implementazioni devono produrre gli stessi byte):
		// lo si verifica sul JSON, non solo sul round-trip, che sarebbe cieco all'ordine.
		const payload = await encryptWithNonce(
			{ t: 'credential', title: 'a', username: 'b', password: 'c', url: 'd', note: 'e' },
			key,
			NONCE
		);
		const plain = await decrypt(payload, key);
		expect(Object.keys(plain)).toEqual(['t', 'title', 'username', 'password', 'url', 'note']);
	});
});
