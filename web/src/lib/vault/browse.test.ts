import { describe, expect, it } from 'vitest';
import type { FolderNode, VaultItem } from '#lib/api/vault-shared.ts';
import { browse, unionOfTags, type ListEntry } from './browse';

function item(id: string): VaultItem {
	return {
		id,
		vaultId: 'vault-1',
		keyVersion: 1,
		ciphertext: `vi1.${id}`,
		createdBy: 'user-1',
		createdAt: '2026-01-01T00:00:00Z',
		updatedAt: '2026-01-01T00:00:00Z'
	};
}

function entry(partial: Partial<ListEntry> & { item: VaultItem }): ListEntry {
	return {
		title: 'senza titolo',
		type: 'text',
		folderId: null,
		tags: [],
		broken: false,
		...partial
	};
}

const tree: FolderNode[] = [
	{ id: 'lavoro', name: 'Lavoro', parentId: null },
	{ id: 'clienti', name: 'Clienti', parentId: 'lavoro' }
];

describe('unionOfTags', () => {
	it('unisce i tag senza duplicati, ordinati', () => {
		const entries = [
			entry({ item: item('1'), tags: ['b', 'a'] }),
			entry({ item: item('2'), tags: ['a', 'c'] })
		];
		expect(unionOfTags(entries)).toEqual(['a', 'b', 'c']);
	});

	it('array vuoto se nessun elemento ha tag', () => {
		expect(unionOfTags([entry({ item: item('1') })])).toEqual([]);
	});
});

describe('browse — modalità sfoglia (query vuota)', () => {
	it('alla radice mostra le cartelle di primo livello + gli elementi senza cartella', () => {
		const entries = [
			entry({ item: item('1'), title: 'Senza cartella' }),
			entry({ item: item('2'), title: 'Dentro Lavoro', folderId: 'lavoro' })
		];
		const result = browse({ entries, tree, currentFolderId: null, query: '', selectedTags: new Set() });

		expect(result).toHaveLength(2);
		expect(result[0]).toMatchObject({ kind: 'folder', node: { id: 'lavoro' } });
		expect(result[1]).toMatchObject({ kind: 'item', entry: { title: 'Senza cartella' } });
	});

	it('mostra solo gli elementi diretti della cartella corrente, non quelli nelle sottocartelle', () => {
		const entries = [
			entry({ item: item('1'), title: 'In Lavoro', folderId: 'lavoro' }),
			entry({ item: item('2'), title: 'In Clienti', folderId: 'clienti' })
		];
		const result = browse({ entries, tree, currentFolderId: 'lavoro', query: '', selectedTags: new Set() });

		const items = result.filter((e) => e.kind === 'item');
		expect(items).toHaveLength(1);
		expect(items[0]).toMatchObject({ entry: { title: 'In Lavoro' } });
		// La sottocartella "Clienti" compare come cartella navigabile.
		expect(result.some((e) => e.kind === 'folder' && e.node.id === 'clienti')).toBe(true);
	});

	it('il conteggio di una cartella conta solo gli elementi diretti', () => {
		const entries = [
			entry({ item: item('1'), folderId: 'lavoro' }),
			entry({ item: item('2'), folderId: 'lavoro' }),
			entry({ item: item('3'), folderId: 'clienti' })
		];
		const result = browse({ entries, tree, currentFolderId: null, query: '', selectedTags: new Set() });
		const lavoro = result.find((e) => e.kind === 'folder' && e.node.id === 'lavoro');
		expect(lavoro).toMatchObject({ itemCount: 2 });
	});

	it('il filtro per tag si applica agli elementi ma non nasconde le cartelle', () => {
		const entries = [
			entry({ item: item('1'), title: 'Con tag', folderId: 'lavoro', tags: ['urgente'] }),
			entry({ item: item('2'), title: 'Senza tag', folderId: 'lavoro' })
		];
		const result = browse({
			entries,
			tree,
			currentFolderId: 'lavoro',
			query: '',
			selectedTags: new Set(['urgente'])
		});
		const items = result.filter((e) => e.kind === 'item');
		expect(items).toHaveLength(1);
		expect(items[0]).toMatchObject({ entry: { title: 'Con tag' } });
		// La sottocartella resta visibile anche se il suo contenuto non combacia col tag.
		expect(result.some((e) => e.kind === 'folder')).toBe(true);
	});
});

describe('browse — modalità ricerca (query non vuota)', () => {
	it('ignora currentFolderId: trova un elemento ovunque si trovi', () => {
		const entries = [entry({ item: item('1'), title: 'Password Wi-Fi', folderId: 'clienti' })];
		const result = browse({
			entries,
			tree,
			currentFolderId: null, // l'utente è alla radice, ma l'elemento è annidato
			query: 'wi-fi',
			selectedTags: new Set()
		});
		expect(result).toHaveLength(1);
		expect(result[0]).toMatchObject({ kind: 'item', entry: { title: 'Password Wi-Fi' } });
	});

	it('la ricerca non distingue maiuscole/minuscole', () => {
		const entries = [entry({ item: item('1'), title: 'MAIUSCOLO' })];
		const result = browse({ entries, tree, currentFolderId: null, query: 'maiuscolo', selectedTags: new Set() });
		expect(result).toHaveLength(1);
	});

	it('trova un elemento per tag, non solo per titolo', () => {
		const entries = [entry({ item: item('1'), title: 'Qualcosa', tags: ['segreto-bancario'] })];
		const result = browse({ entries, tree, currentFolderId: null, query: 'bancario', selectedTags: new Set() });
		expect(result).toHaveLength(1);
	});

	it('ogni risultato porta il percorso della propria cartella', () => {
		const entries = [entry({ item: item('1'), title: 'Dentro Clienti', folderId: 'clienti' })];
		const result = browse({ entries, tree, currentFolderId: null, query: 'clienti', selectedTags: new Set() });
		const itemResult = result.find((e) => e.kind === 'item');
		expect(itemResult).toMatchObject({ pathLabel: 'Lavoro › Clienti' });
	});

	it('una cartella il cui nome combacia compare come scorciatoia di navigazione', () => {
		const result = browse({ entries: [], tree, currentFolderId: null, query: 'lavoro', selectedTags: new Set() });
		expect(result).toHaveLength(1);
		expect(result[0]).toMatchObject({ kind: 'folder', node: { id: 'lavoro' } });
	});

	it('il filtro per tag si compone con la ricerca', () => {
		const entries = [
			entry({ item: item('1'), title: 'Rete casa', tags: ['casa'] }),
			entry({ item: item('2'), title: 'Rete ufficio', tags: ['ufficio'] })
		];
		const result = browse({
			entries,
			tree,
			currentFolderId: null,
			query: 'rete',
			selectedTags: new Set(['casa'])
		});
		expect(result).toHaveLength(1);
		expect(result[0]).toMatchObject({ entry: { title: 'Rete casa' } });
	});
});

describe('browse — casi limite', () => {
	it('nessun elemento né cartella non lancia nulla', () => {
		expect(browse({ entries: [], tree: [], currentFolderId: null, query: '', selectedTags: new Set() })).toEqual(
			[]
		);
	});
});
