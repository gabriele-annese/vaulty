import { describe, expect, it } from 'vitest';
import { detectDelimiter, parseCsv, toCsv } from './csv.ts';

describe('parseCsv', () => {
	it('legge un CSV minimale', () => {
		expect(parseCsv('a,b,c\n1,2,3')).toEqual([
			['a', 'b', 'c'],
			['1', '2', '3']
		]);
	});

	it('conserva una virgola dentro un campo quotato', () => {
		expect(parseCsv('nome,note\n"Rossi, Mario",ciao')).toEqual([
			['nome', 'note'],
			['Rossi, Mario', 'ciao']
		]);
	});

	it('conserva un a capo dentro un campo quotato', () => {
		expect(parseCsv('nome,note\nx,"prima\nseconda"')).toEqual([
			['nome', 'note'],
			['x', 'prima\nseconda']
		]);
	});

	it('legge le virgolette raddoppiate come una virgoletta sola', () => {
		expect(parseCsv('a\n"dice ""ciao"" piano"')).toEqual([['a'], ['dice "ciao" piano']]);
	});

	it('accetta CRLF, LF e CR come terminatori', () => {
		expect(parseCsv('a,b\r\n1,2\r\n')).toEqual([
			['a', 'b'],
			['1', '2']
		]);
		expect(parseCsv('a,b\r1,2')).toEqual([
			['a', 'b'],
			['1', '2']
		]);
	});

	it('legge l’ultima riga anche senza terminatore finale', () => {
		expect(parseCsv('a\n1')).toEqual([['a'], ['1']]);
	});

	it('toglie il BOM di Excel, altrimenti la prima intestazione non combacia mai', () => {
		const rows = parseCsv('﻿name,url\nx,y');
		expect(rows[0][0]).toBe('name');
	});

	it('scarta le righe vuote ma conserva una riga di campi vuoti quotati', () => {
		expect(parseCsv('a,b\n\n1,2\n')).toEqual([
			['a', 'b'],
			['1', '2']
		]);
		expect(parseCsv('a,b\n"",""')).toEqual([
			['a', 'b'],
			['', '']
		]);
	});

	it('riconosce il punto e virgola di Excel', () => {
		expect(parseCsv('a;b\n1;2')).toEqual([
			['a', 'b'],
			['1', '2']
		]);
	});

	it('non si fa ingannare da una virgola dentro un campo quotato nello scegliere il separatore', () => {
		// Separato da `;`, con una virgola dentro un campo: la virgola non deve vincere.
		expect(detectDelimiter('nome;note\n"Rossi, Mario";x')).toBe(';');
	});

	it('restituisce un elenco vuoto per un file vuoto', () => {
		expect(parseCsv('')).toEqual([]);
		expect(parseCsv('\n')).toEqual([]);
	});

	it('conserva un campo vuoto in mezzo alla riga', () => {
		expect(parseCsv('a,b,c\n1,,3')).toEqual([
			['a', 'b', 'c'],
			['1', '', '3']
		]);
	});
});

describe('toCsv', () => {
	it('quota solo quando serve', () => {
		expect(toCsv([['a', 'b'], ['semplice', 'con,virgola']])).toBe('a,b\r\nsemplice,"con,virgola"');
	});

	it('raddoppia le virgolette', () => {
		expect(toCsv([['dice "ciao"']])).toBe('"dice ""ciao"""');
	});

	it('quota un campo con a capo o con spazi ai bordi', () => {
		expect(toCsv([['prima\nseconda']])).toBe('"prima\nseconda"');
		expect(toCsv([[' spazio ']])).toBe('" spazio "');
	});

	it('fa il giro completo con i casi sporchi', () => {
		const rows = [
			['name', 'url', 'password', 'note'],
			['Conto, principale', 'https://esempio.it', 'p"a"ss', 'prima riga\nseconda riga'],
			['', '', '', '']
		];
		expect(parseCsv(toCsv(rows))).toEqual(rows);
	});
});
