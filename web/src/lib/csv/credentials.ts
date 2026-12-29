// Dal CSV alle credenziali del vault e ritorno (D40).
//
// Confine: questo modulo non cifra, non parla di rete e non conosce il vault. Traduce fra
// righe di testo (./csv.ts) e il contenuto applicativo `{t:'credential',…}` di
// #lib/api/vault-shared.ts — stessa divisione dei compiti già in uso lì (quel file fissa la
// forma, la cifratura è del chiamante che conosce l'ItemContext).
import type { VaultItemContent } from '#lib/api/vault-shared.ts';
import { detectDelimiter, parseCsv, toCsv, type Delimiter } from './csv.ts';

/** I campi di Vaulty che una colonna di un CSV può alimentare. */
export type Field = 'title' | 'username' | 'password' | 'url' | 'note' | 'folder' | 'tags';

export const FIELDS: Field[] = ['title', 'username', 'password', 'url', 'note', 'folder', 'tags'];

/** Etichette italiane dei campi, per la schermata di mappatura manuale. */
export const FIELD_LABELS: Record<Field, string> = {
	title: 'Titolo',
	username: 'Nome utente',
	password: 'Password',
	url: 'URL',
	note: 'Nota',
	folder: 'Cartella',
	tags: 'Tag'
};

/** Quale colonna (indice) alimenta quale campo. `null` = nessuna colonna per quel campo. */
export type ColumnMapping = Record<Field, number | null>;

export const EMPTY_MAPPING: ColumnMapping = {
	title: null,
	username: null,
	password: null,
	url: null,
	note: null,
	folder: null,
	tags: null
};

export interface CsvFormat {
	id: string;
	/** Nome mostrato all'utente: "Chrome, Edge, Brave". */
	label: string;
	/** Intestazioni che devono esserci TUTTE perché il formato sia riconosciuto. */
	required: string[];
	/** Per ogni campo, i nomi di intestazione accettati in ordine di preferenza. */
	columns: Partial<Record<Field, string[]>>;
}

/**
 * Normalizza un'intestazione per il confronto: minuscolo, senza spazi ai bordi, senza
 * virgolette residue, spazi interni e trattini bassi uniformati. Firefox scrive
 * `"url"` virgolette comprese; KeePass scrive `Login Name`; Bitwarden `login_username`.
 */
function normalizeHeader(h: string): string {
	return h
		.trim()
		.replace(/^"+|"+$/g, '')
		.toLowerCase()
		.replace(/[\s_-]+/g, ' ')
		.trim();
}

// I formati noti, in ordine di specificità: il primo che combacia vince, quindi i formati
// che sono un soprainsieme di un altro (il nostro export è quello di Chrome più cartella e
// tag) vanno PRIMA di quello che estendono.
export const KNOWN_FORMATS: CsvFormat[] = [
	{
		id: 'vaulty',
		label: 'Vaulty',
		required: ['name', 'url', 'username', 'password', 'folder', 'tags'],
		columns: {
			title: ['name'],
			url: ['url'],
			username: ['username'],
			password: ['password'],
			note: ['note', 'notes'],
			folder: ['folder'],
			tags: ['tags']
		}
	},
	{
		id: 'bitwarden',
		label: 'Bitwarden',
		required: ['name', 'login username', 'login password'],
		columns: {
			title: ['name'],
			username: ['login username'],
			password: ['login password'],
			url: ['login uri'],
			note: ['notes'],
			folder: ['folder']
		}
	},
	{
		id: 'lastpass',
		label: 'LastPass',
		required: ['url', 'username', 'password', 'extra', 'name', 'grouping'],
		columns: {
			title: ['name'],
			username: ['username'],
			password: ['password'],
			url: ['url'],
			note: ['extra'],
			folder: ['grouping']
		}
	},
	{
		id: 'firefox',
		// Firefox non esporta alcun nome: il titolo si ricava dall'URL (vedi titleFor).
		label: 'Firefox',
		required: ['url', 'username', 'password', 'httprealm'],
		columns: {
			url: ['url'],
			username: ['username'],
			password: ['password']
		}
	},
	{
		id: 'keepass',
		label: 'KeePass',
		required: ['account', 'login name', 'password'],
		columns: {
			title: ['account'],
			username: ['login name'],
			password: ['password'],
			url: ['web site'],
			note: ['comments'],
			folder: ['group']
		}
	},
	{
		id: '1password',
		label: '1Password',
		required: ['title', 'password'],
		columns: {
			title: ['title'],
			username: ['username'],
			password: ['password'],
			url: ['url', 'urls', 'website'],
			note: ['notes', 'notesplain'],
			folder: ['vault', 'tags']
		}
	},
	{
		id: 'chrome',
		label: 'Chrome, Edge, Brave',
		required: ['name', 'url', 'username', 'password'],
		columns: {
			title: ['name'],
			url: ['url'],
			username: ['username'],
			password: ['password'],
			note: ['note', 'notes']
		}
	}
];

/** Risolve i nomi di colonna di un formato negli indici reali di QUESTA intestazione. */
function mappingFromFormat(header: string[], format: CsvFormat): ColumnMapping {
	const normalized = header.map(normalizeHeader);
	const mapping: ColumnMapping = { ...EMPTY_MAPPING };
	for (const field of FIELDS) {
		const candidates = format.columns[field];
		if (!candidates) continue;
		for (const name of candidates) {
			const idx = normalized.indexOf(name);
			if (idx !== -1) {
				mapping[field] = idx;
				break;
			}
		}
	}
	return mapping;
}

/** Il formato noto che combacia con questa intestazione, o `null` se nessuno. */
export function detectFormat(header: string[]): CsvFormat | null {
	const normalized = header.map(normalizeHeader);
	return (
		KNOWN_FORMATS.find((f) => f.required.every((r) => normalized.includes(r))) ?? null
	);
}

// Nomi di colonna riconosciuti quando NESSUN formato noto combacia: l'utente può sempre
// correggere a mano, ma partire da una proposta sensata evita di dover mappare sette campi
// per un CSV scritto a mano che usa comunque parole ovvie.
const GENERIC_CANDIDATES: Record<Field, string[]> = {
	title: ['name', 'title', 'nome', 'titolo', 'account', 'site', 'sito'],
	username: ['username', 'user', 'login', 'login name', 'utente', 'nome utente', 'email', 'e mail'],
	password: ['password', 'pass', 'pwd', 'parola chiave'],
	url: ['url', 'uri', 'web site', 'website', 'link', 'indirizzo'],
	note: ['note', 'notes', 'comments', 'comment', 'extra', 'nota', 'commenti'],
	folder: ['folder', 'group', 'grouping', 'cartella', 'gruppo'],
	tags: ['tags', 'tag', 'etichette']
};

/**
 * Proposta di mappatura per un'intestazione sconosciuta. Mai un indovinello cieco: assegna
 * solo colonne il cui nome combacia con una parola riconosciuta, e lascia `null` il resto.
 */
export function guessMapping(header: string[]): ColumnMapping {
	const normalized = header.map(normalizeHeader);
	const mapping: ColumnMapping = { ...EMPTY_MAPPING };
	const taken = new Set<number>();
	for (const field of FIELDS) {
		for (const name of GENERIC_CANDIDATES[field]) {
			const idx = normalized.indexOf(name);
			if (idx !== -1 && !taken.has(idx)) {
				mapping[field] = idx;
				taken.add(idx);
				break;
			}
		}
	}
	return mapping;
}

/** Una credenziale pronta per il vault, prima che le si assegni una cartella reale. */
export interface CredentialDraft {
	title: string;
	username: string;
	password: string;
	url: string;
	note: string;
	/** Nome della cartella dichiarato dal CSV, non un id: la risoluzione è del chiamante. */
	folder: string;
	tags: string[];
}

export interface SkippedRow {
	/** Numero di riga come lo vede l'utente nel file, intestazione compresa. */
	line: number;
	reason: string;
}

export interface MappedRows {
	items: CredentialDraft[];
	skipped: SkippedRow[];
	/** Colonne con dati che nessun campo di Vaulty raccoglie (es. `totp`, `favorite`). */
	ignoredColumns: string[];
}

function cell(row: string[], index: number | null): string {
	if (index === null || index < 0 || index >= row.length) return '';
	return row[index].trim();
}

/**
 * Titolo di una credenziale. Vaulty richiede solo il titolo (D37), ma Firefox non esporta
 * alcun nome: si ricava dall'host dell'URL ("accounts.google.com"), poi dall'URL intero, e
 * solo come ultima spiaggia dal nome utente. Una riga senza nulla di tutto questo è già
 * stata scartata prima di arrivare qui.
 */
function titleFor(draft: Omit<CredentialDraft, 'title'>, declared: string): string {
	if (declared !== '') return declared;
	if (draft.url !== '') {
		try {
			// URL() senza schema lancia: il fallback è l'URL così com'è scritto.
			return new URL(draft.url).hostname || draft.url;
		} catch {
			return draft.url;
		}
	}
	return draft.username !== '' ? draft.username : 'Senza titolo';
}

/**
 * Traduce le righe di dati in credenziali secondo la mappatura data. Una riga viene scartata
 * solo se non ha NIENTE di sostanziale (né password, né URL, né nome utente) — è il caso
 * delle note sicure che Bitwarden mescola alle credenziali nello stesso export — e il motivo
 * viene sempre riportato, mai taciuto.
 *
 * `dataRows` sono le righe SENZA intestazione; `header` serve solo per nominare le colonne
 * ignorate.
 */
export function rowsToCredentials(
	header: string[],
	dataRows: string[][],
	mapping: ColumnMapping
): MappedRows {
	const items: CredentialDraft[] = [];
	const skipped: SkippedRow[] = [];

	const mappedIndexes = new Set(
		FIELDS.map((f) => mapping[f]).filter((i): i is number => i !== null)
	);
	const columnHasData = new Set<number>();

	dataRows.forEach((row, i) => {
		row.forEach((value, idx) => {
			if (value.trim() !== '') columnHasData.add(idx);
		});

		const username = cell(row, mapping.username);
		const password = cell(row, mapping.password);
		const url = cell(row, mapping.url);
		const note = cell(row, mapping.note);
		const folder = cell(row, mapping.folder);
		const tags = cell(row, mapping.tags)
			// La virgola è un separatore sicuro: il form del vault la usa per confermare un
			// tag, quindi un tag non può contenerla (vedi onTagKeydown in item-form.svelte).
			.split(',')
			.map((t) => t.trim())
			.filter((t) => t !== '');

		// +2: l'utente conta da 1 e la prima riga del file è l'intestazione.
		const line = i + 2;

		if (password === '' && url === '' && username === '') {
			skipped.push({ line, reason: 'nessuna password, nessun URL e nessun nome utente' });
			return;
		}

		const rest = { username, password, url, note, folder, tags };
		items.push({ title: titleFor(rest, cell(row, mapping.title)), ...rest });
	});

	const ignoredColumns = header
		.map((name, idx) => ({ name: name.trim(), idx }))
		.filter(({ idx }) => !mappedIndexes.has(idx) && columnHasData.has(idx))
		.map(({ name, idx }) => (name === '' ? `colonna ${idx + 1}` : name));

	return { items, skipped, ignoredColumns };
}

export interface CsvAnalysis extends MappedRows {
	format: CsvFormat | null;
	header: string[];
	dataRows: string[][];
	mapping: ColumnMapping;
	delimiter: Delimiter;
}

/**
 * Analisi completa di un file CSV: separatore, formato, mappatura proposta e righe tradotte.
 * La UI la mostra e lascia correggere la mappatura, poi richiama rowsToCredentials con
 * `header`/`dataRows` già pronti qui dentro, senza rileggere il file.
 *
 * Lancia se il file non contiene nemmeno una riga: è l'unico caso in cui non c'è davvero
 * niente da mostrare.
 */
export function analyzeCsv(text: string, delimiter?: Delimiter): CsvAnalysis {
	const used = delimiter ?? detectDelimiter(text);
	const rows = parseCsv(text, used);
	if (rows.length === 0) throw new Error('Il file è vuoto.');

	const [header, ...dataRows] = rows;
	const format = detectFormat(header);
	const mapping = format ? mappingFromFormat(header, format) : guessMapping(header);

	return {
		format,
		header,
		dataRows,
		mapping,
		delimiter: used,
		...rowsToCredentials(header, dataRows, mapping)
	};
}

/** L'intestazione dell'export di Vaulty. Le prime cinque colonne sono quelle di Chrome. */
export const EXPORT_HEADER = ['name', 'url', 'username', 'password', 'note', 'folder', 'tags'];

/**
 * Compone le righe dell'export. Le prime cinque colonne sono ESATTAMENTE quelle di Chrome,
 * nello stesso ordine, così il file si ri-importa in un browser senza ritocchi; `folder` e
 * `tags` in coda sono l'andata e ritorno di Vaulty con sé stessa (un importatore che non le
 * conosce le ignora, non si rompe).
 *
 * `folderName` traduce un folderId nel nome della cartella: la gerarchia la conosce il
 * chiamante (#lib/vault/folders.ts), non questo modulo.
 */
export function credentialsToRows(
	items: VaultItemContent[],
	folderName: (folderId: string | undefined) => string = () => ''
): string[][] {
	const rows: string[][] = [EXPORT_HEADER];
	for (const item of items) {
		if (item.t !== 'credential') continue;
		rows.push([
			item.title,
			item.url,
			item.username,
			item.password,
			item.note ?? '',
			folderName(item.folderId),
			(item.tags ?? []).join(',')
		]);
	}
	return rows;
}

/** L'intero CSV di export, pronto per il Blob. */
export function credentialsToCsv(
	items: VaultItemContent[],
	folderName?: (folderId: string | undefined) => string
): string {
	return toCsv(credentialsToRows(items, folderName));
}
