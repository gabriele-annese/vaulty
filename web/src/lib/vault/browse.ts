// Logica pura di sfoglia/ricerca/filtro per le pagine del vault (personale e aziendale
// condividono questo file, come già fanno per #lib/api/vault-shared.ts). Prende lo stato
// già decifrato (entries) e l'albero di cartelle già sanificato (vedi #lib/vault/folders.ts)
// e produce l'elenco di voci da mostrare — nessuna rete, nessuna crittografia, nessun
// $state: le pagine orchestrano, questo file filtra.
import type { FolderNode, VaultItem } from '#lib/api/vault-shared.ts';
import { childrenOf, pathLabel } from './folders';

/**
 * Una riga della lista: SOLO titolo/tipo/cartella/tag in chiaro (estratti decifrando
 * l'elemento una volta in fase di caricamento, mai il resto del contenuto 'd') — stesso
 * compromesso già documentato nelle pagine del vault. `folderId`/`tags` sono sempre
 * normalizzati qui (mai `undefined`): `null`/`[]` quando l'elemento non li ha, per non
 * dover ripetere `?? null`/`?? []` in ogni punto che legge una ListEntry.
 */
export interface ListEntry {
	item: VaultItem;
	title: string;
	type: 'text' | 'file' | 'credential';
	folderId: string | null;
	tags: string[];
	/** true se la decifratura per questa riga è fallita (chiave/versione/AAD non combacia). */
	broken: boolean;
}

/**
 * Una voce da mostrare in lista o griglia: una cartella (da navigare) o un elemento.
 *
 * `itemCount` è **ricorsivo** (D42): conta gli elementi della cartella e di tutte le sue
 * sottocartelle. Da non confondere con i conteggi del dialogo di eliminazione cartella nelle
 * pagine del vault, che restano deliberatamente **diretti** perché l'appiattimento sposta solo
 * i figli di un livello.
 */
export type BrowseEntry =
	| { kind: 'folder'; node: FolderNode; itemCount: number }
	| { kind: 'item'; entry: ListEntry; pathLabel?: string };

/** Unione ordinata e senza duplicati di tutti i tag presenti sugli elementi correnti. */
export function unionOfTags(entries: ListEntry[]): string[] {
	const set = new Set<string>();
	for (const e of entries) for (const t of e.tags) set.add(t);
	return [...set].sort((a, b) => a.localeCompare(b));
}

export interface BrowseParams {
	entries: ListEntry[];
	tree: FolderNode[];
	/** Ignorato quando `query` non è vuota (la ricerca è sempre globale). */
	currentFolderId: string | null;
	query: string;
	selectedTags: Set<string>;
}

function matchesTags(entry: ListEntry, selectedTags: Set<string>): boolean {
	if (selectedTags.size === 0) return true;
	return entry.tags.some((t) => selectedTags.has(t));
}

/**
 * Conteggio degli elementi per cartella, **ricorsivo**: una cartella conta anche ciò che sta
 * nelle sue sottocartelle, a qualunque profondità (D42). Una cartella che contiene qualcosa non
 * deve dichiararsi vuota solo perché quel qualcosa è un livello più in giù.
 *
 * Calcolato una volta sola per chiamata di `browse()` invece che dentro il `.map` delle
 * cartelle: si risale la catena dei genitori di OGNI elemento incrementando ciascun antenato,
 * quindi O(elementi × profondità), contro O(cartelle × nodi × elementi) che costerebbe chiamare
 * `descendantIds` per ogni cartella.
 *
 * Non chiama `folderPath` in ciclo — che pure fa la stessa risalita — perché quella ricostruisce
 * la mappa id→nodo a ogni invocazione: qui la si costruisce una volta e si cammina. La
 * protezione dai cicli è la stessa (`seen`), e serve davvero: `sanitizeFolderTree` li esclude,
 * ma questo file riceve l'albero come parametro e non può darlo per scontato.
 */
function countsByFolder(tree: FolderNode[], entries: ListEntry[]): Map<string, number> {
	const byId = new Map(tree.map((n) => [n.id, n]));
	const counts = new Map<string, number>();

	for (const entry of entries) {
		const seen = new Set<string>();
		let current = entry.folderId;
		while (current !== null) {
			if (seen.has(current)) break; // ciclo: ci siamo già passati
			const node = byId.get(current);
			if (!node) break; // riferimento rotto: la risalita si ferma dov'è arrivata
			seen.add(current);
			counts.set(current, (counts.get(current) ?? 0) + 1);
			current = node.parentId;
		}
	}
	return counts;
}

function sortEntries(a: BrowseEntry, b: BrowseEntry): number {
	// Cartelle sempre prima degli elementi (desktop-style), poi ordine alfabetico del
	// nome/titolo — stesso criterio in modalità sfoglia e in modalità ricerca.
	if (a.kind !== b.kind) return a.kind === 'folder' ? -1 : 1;
	const nameOf = (e: BrowseEntry) => (e.kind === 'folder' ? e.node.name : e.entry.title);
	return nameOf(a).localeCompare(nameOf(b));
}

/**
 * Query vuota → modalità sfoglia: sottocartelle dirette + elementi diretti di
 * `currentFolderId` (null = radice), filtrati per tag se richiesto.
 *
 * Query non vuota → modalità ricerca GLOBALE: ignora `currentFolderId` di proposito (con
 * 30+ elementi l'utente spesso non ricorda in quale cartella sia qualcosa — vedi il
 * contesto del piano), cerca su TUTTO il vault. Un elemento compare se il titolo o un suo
 * tag contengono `query` (senza distinzione maiuscole/minuscole); una cartella il cui NOME
 * contiene `query` compare come scorciatoia di navigazione (stesso trattamento, utile
 * quando si ricorda il nome di una cartella ma non cosa c'è dentro). Ogni elemento
 * risultato porta `pathLabel` (il percorso della sua cartella) per dare contesto fuori dal
 * normale sfoglia.
 */
export function browse(params: BrowseParams): BrowseEntry[] {
	const { entries, tree, currentFolderId, query, selectedTags } = params;
	const q = query.trim().toLowerCase();

	// Una sola passata per entrambi i rami: le cartelle mostrate cambiano, il conteggio no.
	const counts = countsByFolder(tree, entries);

	if (q === '') {
		const folders: BrowseEntry[] = childrenOf(tree, currentFolderId).map((node) => ({
			kind: 'folder',
			node,
			itemCount: counts.get(node.id) ?? 0
		}));
		const items: BrowseEntry[] = entries
			.filter((e) => e.folderId === currentFolderId && matchesTags(e, selectedTags))
			.map((entry) => ({ kind: 'item', entry }));
		return [...folders, ...items].sort(sortEntries);
	}

	const matchingFolders: BrowseEntry[] = tree
		.filter((n) => n.name.toLowerCase().includes(q))
		.map((node) => ({
			kind: 'folder',
			node,
			itemCount: counts.get(node.id) ?? 0
		}));
	const matchingItems: BrowseEntry[] = entries
		.filter(
			(e) =>
				matchesTags(e, selectedTags) &&
				(e.title.toLowerCase().includes(q) || e.tags.some((t) => t.toLowerCase().includes(q)))
		)
		.map((entry) => ({ kind: 'item', entry, pathLabel: pathLabel(tree, entry.folderId) }));
	return [...matchingFolders, ...matchingItems].sort(sortEntries);
}
