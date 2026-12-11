import { describe, expect, it } from 'vitest';
import type { FolderNode } from '#lib/api/vault-shared.ts';
import {
	childrenOf,
	createFolder,
	deleteFolderFlattenUp,
	descendantIds,
	FolderCycleError,
	folderPath,
	moveFolder,
	pathLabel,
	renameFolder,
	rootFolders,
	sanitizeFolderTree
} from './folders';

// Albero di prova: Lavoro > Clienti > Acme, più Personale (root) senza figli.
function sampleTree(): FolderNode[] {
	return [
		{ id: 'lavoro', name: 'Lavoro', parentId: null },
		{ id: 'clienti', name: 'Clienti', parentId: 'lavoro' },
		{ id: 'acme', name: 'Acme', parentId: 'clienti' },
		{ id: 'personale', name: 'Personale', parentId: null }
	];
}

describe('rootFolders / childrenOf', () => {
	it('rootFolders ritorna solo le cartelle di primo livello, ordinate per nome', () => {
		expect(rootFolders(sampleTree()).map((n) => n.id)).toEqual(['lavoro', 'personale']);
	});

	it('childrenOf ritorna le figlie dirette, non i nipoti', () => {
		expect(childrenOf(sampleTree(), 'lavoro').map((n) => n.id)).toEqual(['clienti']);
		expect(childrenOf(sampleTree(), 'clienti').map((n) => n.id)).toEqual(['acme']);
		expect(childrenOf(sampleTree(), 'acme')).toEqual([]);
	});
});

describe('folderPath / pathLabel', () => {
	it('la radice ha un percorso vuoto', () => {
		expect(folderPath(sampleTree(), null)).toEqual([]);
		expect(pathLabel(sampleTree(), null)).toBe('');
	});

	it('una cartella di primo livello ha un percorso di un solo elemento', () => {
		expect(pathLabel(sampleTree(), 'lavoro')).toBe('Lavoro');
	});

	it('una cartella annidata ha il percorso completo dalla radice', () => {
		expect(pathLabel(sampleTree(), 'acme')).toBe('Lavoro › Clienti › Acme');
	});

	it('un id inesistente produce un percorso vuoto, mai un errore', () => {
		expect(folderPath(sampleTree(), 'non-esiste')).toEqual([]);
	});
});

describe('descendantIds', () => {
	it('ritorna tutti i discendenti a qualunque profondità, non se stesso', () => {
		expect(descendantIds(sampleTree(), 'lavoro')).toEqual(new Set(['clienti', 'acme']));
		expect(descendantIds(sampleTree(), 'acme')).toEqual(new Set());
	});
});

describe('createFolder / renameFolder', () => {
	it('crea una cartella con un id nuovo e la aggiunge alla fine', () => {
		const tree = createFolder(sampleTree(), '  Nuova  ', 'lavoro');
		expect(tree).toHaveLength(5);
		const created = tree[4];
		expect(created.name).toBe('Nuova'); // trim applicato
		expect(created.parentId).toBe('lavoro');
		expect(created.id).not.toBe('');
	});

	it('rinomina senza cambiare id/parentId', () => {
		const tree = renameFolder(sampleTree(), 'clienti', '  Clienti VIP  ');
		const renamed = tree.find((n) => n.id === 'clienti')!;
		expect(renamed.name).toBe('Clienti VIP');
		expect(renamed.parentId).toBe('lavoro');
	});
});

describe('moveFolder', () => {
	it('sposta una cartella sotto un nuovo genitore valido', () => {
		const tree = moveFolder(sampleTree(), 'acme', 'personale');
		expect(tree.find((n) => n.id === 'acme')?.parentId).toBe('personale');
	});

	it('sposta una cartella alla radice con parentId null', () => {
		const tree = moveFolder(sampleTree(), 'clienti', null);
		expect(tree.find((n) => n.id === 'clienti')?.parentId).toBeNull();
	});

	it('rifiuta di spostare una cartella dentro se stessa', () => {
		expect(() => moveFolder(sampleTree(), 'lavoro', 'lavoro')).toThrow(FolderCycleError);
	});

	it('rifiuta di spostare una cartella dentro una sua discendente', () => {
		expect(() => moveFolder(sampleTree(), 'lavoro', 'acme')).toThrow(FolderCycleError);
	});

	it('lancia un errore normale (non FolderCycleError) per un id inesistente', () => {
		expect(() => moveFolder(sampleTree(), 'non-esiste', 'lavoro')).toThrow();
		expect(() => moveFolder(sampleTree(), 'non-esiste', 'lavoro')).not.toThrow(FolderCycleError);
	});
});

describe('deleteFolderFlattenUp', () => {
	it('elimina una cartella senza figli: l\'albero perde solo quel nodo', () => {
		const { tree, newParentId } = deleteFolderFlattenUp(sampleTree(), 'personale');
		expect(tree.find((n) => n.id === 'personale')).toBeUndefined();
		expect(tree).toHaveLength(3);
		expect(newParentId).toBeNull();
	});

	it('elimina una cartella con una sottocartella diretta: la sottocartella sale al genitore della eliminata', () => {
		const { tree, newParentId } = deleteFolderFlattenUp(sampleTree(), 'clienti');
		expect(tree.find((n) => n.id === 'clienti')).toBeUndefined();
		expect(tree.find((n) => n.id === 'acme')?.parentId).toBe('lavoro'); // non più 'clienti'
		expect(newParentId).toBe('lavoro');
	});

	it('elimina una cartella di primo livello con figli: i figli salgono alla radice', () => {
		const { tree, newParentId } = deleteFolderFlattenUp(sampleTree(), 'lavoro');
		expect(tree.find((n) => n.id === 'clienti')?.parentId).toBeNull();
		expect(newParentId).toBeNull();
	});

	it('lancia un errore per un id inesistente', () => {
		expect(() => deleteFolderFlattenUp(sampleTree(), 'non-esiste')).toThrow();
	});
});

describe('sanitizeFolderTree', () => {
	it('lascia invariato un albero già valido', () => {
		expect(sanitizeFolderTree(sampleTree())).toEqual(sampleTree());
	});

	it('riporta alla radice un nodo con parentId che punta a un id inesistente', () => {
		const broken: FolderNode[] = [{ id: 'a', name: 'A', parentId: 'fantasma' }];
		expect(sanitizeFolderTree(broken)).toEqual([{ id: 'a', name: 'A', parentId: null }]);
	});

	it('riporta alla radice un nodo che è genitore di se stesso', () => {
		const broken: FolderNode[] = [{ id: 'a', name: 'A', parentId: 'a' }];
		expect(sanitizeFolderTree(broken)).toEqual([{ id: 'a', name: 'A', parentId: null }]);
	});

	it('tronca un ciclo (a genitore di b, b genitore di a) senza entrare in un loop infinito', () => {
		const broken: FolderNode[] = [
			{ id: 'a', name: 'A', parentId: 'b' },
			{ id: 'b', name: 'B', parentId: 'a' }
		];
		const fixed = sanitizeFolderTree(broken);
		// Qualunque sia la risoluzione esatta, il risultato non deve più contenere un
		// ciclo: deve esistere un percorso finito alla radice per ogni nodo.
		for (const n of fixed) {
			expect(folderPath(fixed, n.id).length).toBeLessThanOrEqual(fixed.length);
		}
		expect(fixed.some((n) => n.parentId === null)).toBe(true);
	});

	it('albero vuoto non lancia nulla', () => {
		expect(sanitizeFolderTree([])).toEqual([]);
	});
});
