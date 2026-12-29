import { describe, expect, it, vi } from 'vitest';
import type { FolderNode, VaultItem, VaultItemContent } from '#lib/api/vault-shared.ts';
import type { ListEntry } from './browse.ts';
import type { CredentialDraft } from '#lib/csv/credentials.ts';
import {
	collectCredentials,
	duplicateKey,
	exportFileName,
	folderNameResolver,
	importCredentials,
	resolveFolderId
} from './csv-flow.ts';

function item(id: string): VaultItem {
	return {
		id,
		vaultId: 'v1',
		keyVersion: 1,
		ciphertext: 'vi1.finto',
		createdBy: 'u1',
		createdAt: '2026-01-01T00:00:00Z',
		updatedAt: '2026-01-01T00:00:00Z'
	};
}

function entry(id: string, type: ListEntry['type'], broken = false): ListEntry {
	return { item: item(id), title: id, type, folderId: null, tags: [], broken };
}

/** Titolo di un contenuto salvato. Il registro cartelle non ne ha: nei test non capita mai. */
function titleOf(c: VaultItemContent): string {
	return c.t === 'folders' ? '(registro)' : c.title;
}

function draft(over: Partial<CredentialDraft> = {}): CredentialDraft {
	return {
		title: 'Acme',
		username: 'mario',
		password: 'segreta',
		url: 'https://acme.example',
		note: '',
		folder: '',
		tags: [],
		...over
	};
}

describe('collectCredentials', () => {
	it('decifra solo le credenziali, mai testi o file', async () => {
		const decrypt = vi.fn(
			async (it: VaultItem): Promise<VaultItemContent> => ({
				t: 'credential',
				title: it.id,
				username: 'u',
				password: 'p',
				url: ''
			})
		);
		const { credentials, failed } = await collectCredentials(
			[entry('a', 'credential'), entry('b', 'text'), entry('c', 'file'), entry('d', 'credential')],
			decrypt
		);
		expect(credentials.map(titleOf)).toEqual(['a', 'd']);
		expect(failed).toBe(0);
		expect(decrypt).toHaveBeenCalledTimes(2);
	});

	it('conta una voce illeggibile senza nemmeno tentare di decifrarla', async () => {
		const decrypt = vi.fn();
		const { credentials, failed } = await collectCredentials([entry('x', 'credential', true)], decrypt);
		expect(credentials).toEqual([]);
		expect(failed).toBe(1);
		expect(decrypt).not.toHaveBeenCalled();
	});

	it('una decifratura fallita non interrompe le altre', async () => {
		const decrypt = vi.fn(async (it: VaultItem): Promise<VaultItemContent> => {
			if (it.id === 'rotto') throw new Error('AAD non combacia');
			return { t: 'credential', title: it.id, username: '', password: 'p', url: '' };
		});
		const { credentials, failed } = await collectCredentials(
			[entry('rotto', 'credential'), entry('sano', 'credential')],
			decrypt
		);
		expect(credentials.map(titleOf)).toEqual(['sano']);
		expect(failed).toBe(1);
	});
});

describe('folderNameResolver / exportFileName', () => {
	const tree: FolderNode[] = [
		{ id: 'f1', name: 'Lavoro', parentId: null },
		{ id: 'f2', name: 'Clienti', parentId: 'f1' }
	];

	it('esporta il percorso completo, non il solo nome foglia', () => {
		expect(folderNameResolver(tree)('f2')).toBe('Lavoro › Clienti');
	});

	it('esporta una cella vuota per un elemento senza cartella', () => {
		expect(folderNameResolver(tree)(undefined)).toBe('');
	});

	it('nomina il file con la data', () => {
		expect(exportFileName(new Date(2026, 11, 29))).toBe('vaulty-credenziali-2026-12-29.csv');
	});
});

describe('resolveFolderId', () => {
	const tree: FolderNode[] = [
		{ id: 'f1', name: 'Lavoro', parentId: null },
		{ id: 'f2', name: 'Clienti', parentId: 'f1' }
	];

	it('ritrova una cartella dal percorso completo scritto dal nostro export', () => {
		const r = resolveFolderId(tree, 'Lavoro › Clienti');
		expect(r.folderId).toBe('f2');
		expect(r.tree).toBe(tree); // nessuna cartella creata
	});

	it('ritrova una cartella dal solo nome, come la scrive Bitwarden', () => {
		expect(resolveFolderId(tree, 'lavoro').folderId).toBe('f1');
	});

	it('crea una cartella di primo livello quando non esiste nulla di simile', () => {
		const r = resolveFolderId(tree, 'Personale');
		expect(r.tree).toHaveLength(3);
		expect(r.tree[2]).toMatchObject({ name: 'Personale', parentId: null });
		expect(r.folderId).toBe(r.tree[2].id);
	});

	it('una cella vuota non crea nulla', () => {
		const r = resolveFolderId(tree, '   ');
		expect(r.tree).toBe(tree);
		expect(r.folderId).toBeUndefined();
	});
});

describe('importCredentials', () => {
	function params(over: Partial<Parameters<typeof importCredentials>[0]> = {}) {
		const saved: VaultItemContent[] = [];
		return {
			saved,
			args: {
				drafts: [draft()],
				destinationFolderId: null,
				useCsvFolders: false,
				skipDuplicates: false,
				existing: new Set<string>(),
				tree: [] as FolderNode[],
				save: async (c: VaultItemContent) => {
					saved.push(c);
				},
				saveTree: async () => {},
				stillUnlocked: () => true,
				...over
			}
		};
	}

	it('compone una credenziale senza campi vuoti inutili', async () => {
		const { saved, args } = params();
		const outcome = await importCredentials(args);
		expect(outcome.created).toBe(1);
		expect(saved[0]).toEqual({
			t: 'credential',
			title: 'Acme',
			username: 'mario',
			password: 'segreta',
			url: 'https://acme.example',
			note: undefined,
			folderId: undefined,
			tags: undefined
		});
	});

	it('salta i duplicati quando richiesto, e li conta', async () => {
		const { saved, args } = params({
			drafts: [draft(), draft({ title: 'Altro' })],
			skipDuplicates: true,
			existing: new Set([duplicateKey(draft())])
		});
		const outcome = await importCredentials(args);
		expect(outcome).toMatchObject({ created: 1, duplicates: 1 });
		expect(saved.map(titleOf)).toEqual(['Altro']);
	});

	it('considera duplicate due righe identiche dentro lo stesso file', async () => {
		const { args } = params({ drafts: [draft(), draft()], skipDuplicates: true });
		const outcome = await importCredentials(args);
		expect(outcome).toMatchObject({ created: 1, duplicates: 1 });
	});

	it('importa i duplicati quando non si chiede di saltarli', async () => {
		const { args } = params({
			drafts: [draft(), draft()],
			skipDuplicates: false,
			existing: new Set([duplicateKey(draft())])
		});
		const outcome = await importCredentials(args);
		expect(outcome).toMatchObject({ created: 2, duplicates: 0 });
	});

	it('mette ogni riga nella cartella del CSV e salva l’albero UNA volta sola', async () => {
		const saveTree = vi.fn(async (_tree: FolderNode[]) => {});
		const { saved, args } = params({
			drafts: [draft({ folder: 'Lavoro' }), draft({ title: 'B', folder: 'Lavoro' }), draft({ title: 'C', folder: 'Casa' })],
			useCsvFolders: true,
			saveTree
		});
		const outcome = await importCredentials(args);
		expect(outcome.created).toBe(3);
		// Due cartelle create, non tre: la seconda riga riusa "Lavoro".
		expect(saveTree).toHaveBeenCalledTimes(1);
		expect(saveTree.mock.calls[0][0]).toHaveLength(2);
		expect(saved[0].t === 'credential' && saved[0].folderId).toBe(
			saved[1].t === 'credential' ? saved[1].folderId : undefined
		);
	});

	it('non tocca l’albero quando nessuna cartella va creata', async () => {
		const saveTree = vi.fn(async (_tree: FolderNode[]) => {});
		const { args } = params({ destinationFolderId: 'f1', saveTree });
		await importCredentials(args);
		expect(saveTree).not.toHaveBeenCalled();
	});

	it('usa la cartella di destinazione quando non segue quelle del CSV', async () => {
		const { saved, args } = params({
			drafts: [draft({ folder: 'Ignorata' })],
			destinationFolderId: 'f-scelta',
			useCsvFolders: false
		});
		await importCredentials(args);
		expect(saved[0].t === 'credential' && saved[0].folderId).toBe('f-scelta');
	});

	it('una riga fallita non ferma le altre e riporta il motivo', async () => {
		const { args } = params({
			drafts: [draft({ title: 'Rotta' }), draft({ title: 'Buona' })],
			save: async (c: VaultItemContent) => {
				if (titleOf(c) === 'Rotta') throw new Error('il server ha rifiutato');
			}
		});
		const outcome = await importCredentials(args);
		expect(outcome.created).toBe(1);
		expect(outcome.failures).toEqual([{ title: 'Rotta', reason: 'il server ha rifiutato' }]);
		expect(outcome.interrupted).toBe(false);
	});

	it('si ferma pulito se il vault si blocca a metà, senza fallire riga per riga', async () => {
		// Il timeout di inattività può scattare durante un import lungo: da quel momento ogni
		// cifratura fallirebbe, e l'utente vedrebbe solo una fila di errori senza capire perché.
		let unlocked = true;
		const { saved, args } = params({
			drafts: [draft({ title: 'A' }), draft({ title: 'B' }), draft({ title: 'C' })],
			stillUnlocked: () => unlocked,
			save: async (c: VaultItemContent) => {
				saved.push(c);
				if (titleOf(c) === 'A') unlocked = false;
			}
		});
		const outcome = await importCredentials(args);
		expect(outcome.created).toBe(1);
		expect(outcome.interrupted).toBe(true);
		expect(outcome.failures).toEqual([]);
		expect(saved.map(titleOf)).toEqual(['A']);
	});

	it('riporta l’avanzamento a ogni riga, duplicati compresi', async () => {
		const onProgress = vi.fn();
		const { args } = params({
			drafts: [draft(), draft({ title: 'B' })],
			skipDuplicates: true,
			existing: new Set([duplicateKey(draft())]),
			onProgress
		});
		await importCredentials(args);
		expect(onProgress.mock.calls).toEqual([
			[1, 2],
			[2, 2]
		]);
	});

	it('se l’albero non si salva, le credenziali restano importate e lo dice', async () => {
		const { args } = params({
			drafts: [draft({ folder: 'Nuova' })],
			useCsvFolders: true,
			saveTree: async () => {
				throw new Error('rete giù');
			}
		});
		const outcome = await importCredentials(args);
		expect(outcome.created).toBe(1);
		expect(outcome.failures[0].title).toBe('Cartelle');
	});
});
