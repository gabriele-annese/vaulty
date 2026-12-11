// Algoritmi puri sull'albero di cartelle di UN vault (vedi FolderNode in
// #lib/api/vault-shared.ts). Nessuna dipendenza da rete/crypto/stato Svelte qui dentro:
// ogni funzione prende un array di FolderNode e ne ritorna uno nuovo (mai mutato in place,
// stesso stile funzionale del resto del progetto) — il salvataggio (re-cifratura +
// updateItem del registro) resta compito di chi chiama, nelle pagine del vault.
//
// L'unica proprietà che le pagine possono assumere per costruzione: ogni id esistente in
// `tree` è stabile e univoco (generato qui con crypto.randomUUID()); gli elementi normali
// referenziano una cartella per questo id, mai per nome — rinominare una cartella non
// tocca mai alcun elemento.
import type { FolderNode } from '#lib/api/vault-shared.ts';

/** Lanciato da moveFolder quando il movimento richiesto creerebbe un ciclo nell'albero. */
export class FolderCycleError extends Error {
	constructor(message = 'Non puoi spostare una cartella dentro se stessa o una sua sottocartella.') {
		super(message);
		this.name = 'FolderCycleError';
	}
}

/** Cartelle di primo livello (figlie della radice virtuale, parentId === null). */
export function rootFolders(tree: FolderNode[]): FolderNode[] {
	return childrenOf(tree, null);
}

/** Figlie dirette di `parentId` (null = radice), ordinate per nome. */
export function childrenOf(tree: FolderNode[], parentId: string | null): FolderNode[] {
	return tree.filter((n) => n.parentId === parentId).sort((a, b) => a.name.localeCompare(b.name));
}

/**
 * Percorso dalla radice a `id` incluso (es. [Lavoro, Clienti] per una cartella "Clienti"
 * dentro "Lavoro"). `id === null` (radice) → []. Si ferma e ignora il resto se incontra un
 * riferimento rotto (parentId che punta a un id inesistente): non deve mai entrare in un
 * ciclo infinito anche su un albero non ancora sanificato — difesa in profondità, oltre a
 * sanitizeFolderTree.
 */
export function folderPath(tree: FolderNode[], id: string | null): FolderNode[] {
	if (id === null) return [];
	const byId = new Map(tree.map((n) => [n.id, n]));
	const path: FolderNode[] = [];
	const seen = new Set<string>();
	let current: string | null = id;
	while (current !== null) {
		if (seen.has(current)) break; // ciclo: ci siamo già passati, ci fermiamo qui
		const node = byId.get(current);
		if (!node) break; // riferimento rotto: il percorso si ferma dov'è arrivato
		seen.add(current);
		path.unshift(node);
		current = node.parentId;
	}
	return path;
}

/** Etichetta leggibile del percorso, es. "Lavoro › Clienti". '' per la radice. */
export function pathLabel(tree: FolderNode[], id: string | null): string {
	return folderPath(tree, id)
		.map((n) => n.name)
		.join(' › ');
}

/** Tutti gli id discendenti di `id` (non incluso), a qualunque profondità. */
export function descendantIds(tree: FolderNode[], id: string): Set<string> {
	const out = new Set<string>();
	const stack = [id];
	while (stack.length > 0) {
		const parent = stack.pop()!;
		for (const n of tree) {
			if (n.parentId === parent && !out.has(n.id)) {
				out.add(n.id);
				stack.push(n.id);
			}
		}
	}
	return out;
}

/** Crea una cartella con un nuovo id e la aggiunge all'albero. */
export function createFolder(tree: FolderNode[], name: string, parentId: string | null): FolderNode[] {
	const node: FolderNode = { id: crypto.randomUUID(), name: name.trim(), parentId };
	return [...tree, node];
}

/** Rinomina la cartella `id` (il suo id resta invariato: nessun elemento va aggiornato). */
export function renameFolder(tree: FolderNode[], id: string, name: string): FolderNode[] {
	return tree.map((n) => (n.id === id ? { ...n, name: name.trim() } : n));
}

/**
 * Sposta la cartella `id` sotto `newParentId` (null = radice). Lancia FolderCycleError se
 * la destinazione è la cartella stessa o una sua discendente (sposterebbe la cartella
 * dentro se stessa, un ciclo). Lancia un Error normale se `id` non esiste in `tree` — un
 * id inesistente passato qui è sempre un bug di chi chiama, non un caso da gestire in
 * silenzio.
 */
export function moveFolder(tree: FolderNode[], id: string, newParentId: string | null): FolderNode[] {
	if (!tree.some((n) => n.id === id)) {
		throw new Error(`moveFolder: cartella "${id}" non trovata`);
	}
	if (newParentId === id || (newParentId !== null && descendantIds(tree, id).has(newParentId))) {
		throw new FolderCycleError();
	}
	return tree.map((n) => (n.id === id ? { ...n, parentId: newParentId } : n));
}

/**
 * Elimina la cartella `id` "appiattendo verso l'alto": le sue sottocartelle DIRETTE
 * diventano figlie del suo genitore (mai cancellate), la cartella stessa viene rimossa.
 * NON tocca in alcun modo gli elementi normali: è compito del chiamante trovare ogni
 * ListEntry con folderId === id e aggiornarne il campo (decifra → folderId = newParentId
 * → ricifra → updateItem), una chiamata di rete per elemento — costo che il dialogo di
 * conferma nella UI deve comunicare prima di procedere, non una sorpresa silenziosa.
 */
export function deleteFolderFlattenUp(
	tree: FolderNode[],
	id: string
): { tree: FolderNode[]; newParentId: string | null } {
	const node = tree.find((n) => n.id === id);
	if (!node) {
		throw new Error(`deleteFolderFlattenUp: cartella "${id}" non trovata`);
	}
	const newParentId = node.parentId;
	const nextTree = tree
		.filter((n) => n.id !== id)
		.map((n) => (n.parentId === id ? { ...n, parentId: newParentId } : n));
	return { tree: nextTree, newParentId };
}

/**
 * Rende sicuro un albero letto dal registro cifrato: decodeItemContent ha già verificato
 * la FORMA di ogni nodo (id/name/parentId del tipo giusto), ma non può verificare che i
 * riferimenti tra nodi siano coerenti — un registro corrotto, di una versione futura, o
 * scritto da un client con un bug potrebbe contenere un parentId che punta a un id
 * inesistente (orfano) o un ciclo (A genitore di B genitore di A). In nessuno di questi
 * casi l'elenco degli elementi deve rompersi: qui si riporta ogni orfano alla radice e si
 * tronca ogni ciclo trovato (il nodo dove il ciclo si richiude torna alla radice), mai un
 * throw — solo un log per capire che è successo, se capita davvero.
 */
export function sanitizeFolderTree(tree: FolderNode[]): FolderNode[] {
	const ids = new Set(tree.map((n) => n.id));
	let fixed = tree.map((n) => {
		if (n.parentId !== null && (n.parentId === n.id || !ids.has(n.parentId))) {
			console.error('vault: cartella con parentId non valido, riportata alla radice', n.id);
			return { ...n, parentId: null };
		}
		return n;
	});

	const byId = new Map(fixed.map((n) => [n.id, n]));
	for (const n of fixed) {
		const seen = new Set<string>([n.id]);
		let current = n.parentId;
		while (current !== null) {
			if (seen.has(current)) {
				console.error('vault: ciclo nel registro cartelle troncato', n.id);
				fixed = fixed.map((x) => (x.id === n.id ? { ...x, parentId: null } : x));
				break;
			}
			seen.add(current);
			current = byId.get(current)?.parentId ?? null;
		}
	}
	return fixed;
}
