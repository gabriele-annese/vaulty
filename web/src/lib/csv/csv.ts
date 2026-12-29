// Lettura e scrittura di CSV secondo RFC 4180, senza dipendenze esterne.
//
// Perché scriverlo invece di installare una libreria: un CSV di password passa interamente
// per questo codice, in chiaro, prima di essere cifrato. Una dipendenza qui sarebbe una
// dipendenza DENTRO il perimetro zero-knowledge, da sorvegliare a ogni aggiornamento (vedi
// docs/THREAT_MODEL.md, T6: il codice che gira nel browser è il confine di fiducia). Il
// formato è piccolo e completamente specificato: ~80 righe contro quella superficie.
//
// Questo modulo non sa nulla di credenziali né di vault: conosce solo righe e campi. La
// semantica (quale colonna è la password) sta in ./credentials.ts.

/** Il separatore di campo. I CSV italiani di Excel usano spesso `;`, non `,`. */
export type Delimiter = ',' | ';' | '\t';

const DELIMITERS: Delimiter[] = [',', ';', '\t'];

/**
 * Indovina il separatore contando le occorrenze FUORI dalle virgolette nella prima riga
 * logica. Conta fuori dalle virgolette perché un campo come `"Rossi, Mario"` in un file
 * separato da `;` altrimenti farebbe vincere la virgola.
 */
export function detectDelimiter(text: string): Delimiter {
	const counts = new Map<Delimiter, number>(DELIMITERS.map((d) => [d, 0]));
	let inQuotes = false;
	for (let i = 0; i < text.length; i++) {
		const c = text[i];
		if (c === '"') {
			// Virgoletta raddoppiata dentro un campo quotato: non apre né chiude.
			if (inQuotes && text[i + 1] === '"') {
				i++;
				continue;
			}
			inQuotes = !inQuotes;
			continue;
		}
		if (!inQuotes) {
			if (c === '\n' || c === '\r') break; // fine della prima riga logica
			const d = DELIMITERS.find((x) => x === c);
			if (d) counts.set(d, (counts.get(d) ?? 0) + 1);
		}
	}
	// A parità (tipicamente zero occorrenze: una sola colonna) vince la virgola, che è il
	// separatore dello standard e quello di ogni browser.
	let best: Delimiter = ',';
	for (const d of DELIMITERS) {
		if ((counts.get(d) ?? 0) > (counts.get(best) ?? 0)) best = d;
	}
	return best;
}

/**
 * Scompone un CSV in righe di campi. Gestisce: BOM, terminatori CRLF/LF/CR, campi quotati
 * con virgolette raddoppiate, virgole e a capo DENTRO un campo quotato, ultima riga senza
 * terminatore.
 *
 * Le righe completamente vuote vengono scartate (un file che finisce con un a capo non
 * produce una riga fantasma in coda), ma una riga di campi vuoti quotati (`"",""`) è una
 * riga vera e viene conservata: è un dato, non un artefatto del formato.
 */
export function parseCsv(text: string, delimiter?: Delimiter): string[][] {
	// BOM: Excel lo scrive sempre, e senza toglierlo la prima intestazione diventerebbe
	// "﻿name" e nessun riconoscimento di formato combacerebbe mai.
	const input = text.charCodeAt(0) === 0xfeff ? text.slice(1) : text;
	const sep = delimiter ?? detectDelimiter(input);

	const rows: string[][] = [];
	let row: string[] = [];
	let field = '';
	let inQuotes = false;
	let fieldWasQuoted = false;

	const endField = () => {
		row.push(field);
		field = '';
		fieldWasQuoted = false;
	};
	const endRow = () => {
		endField();
		// Riga vuota = una sola cella vuota mai quotata. Vedi la nota nel doc-comment.
		if (!(row.length === 1 && row[0] === '')) rows.push(row);
		row = [];
	};

	for (let i = 0; i < input.length; i++) {
		const c = input[i];

		if (inQuotes) {
			if (c === '"') {
				if (input[i + 1] === '"') {
					field += '"';
					i++;
				} else {
					inQuotes = false;
				}
			} else {
				field += c;
			}
			continue;
		}

		if (c === '"' && field === '') {
			inQuotes = true;
			fieldWasQuoted = true;
			continue;
		}
		if (c === sep) {
			endField();
			continue;
		}
		if (c === '\r') {
			// CRLF conta come un terminatore solo, CR da solo come terminatore.
			if (input[i + 1] === '\n') i++;
			endRow();
			continue;
		}
		if (c === '\n') {
			endRow();
			continue;
		}
		field += c;
	}

	// Ultima riga senza terminatore finale.
	if (field !== '' || fieldWasQuoted || row.length > 0) endRow();

	return rows;
}

/** Quota un campo solo se necessario: separatore, virgolette, a capo o spazi ai bordi. */
function quoteField(value: string, sep: Delimiter): string {
	const needsQuotes =
		value.includes(sep) ||
		value.includes('"') ||
		value.includes('\n') ||
		value.includes('\r') ||
		value !== value.trim();
	if (!needsQuotes) return value;
	return `"${value.replace(/"/g, '""')}"`;
}

/**
 * Compone un CSV. Terminatore CRLF come prescrive RFC 4180 (ed è anche quello che Excel si
 * aspetta su Windows; ogni importatore legge comunque entrambi).
 */
export function toCsv(rows: string[][], delimiter: Delimiter = ','): string {
	return rows.map((r) => r.map((f) => quoteField(f, delimiter)).join(delimiter)).join('\r\n');
}
