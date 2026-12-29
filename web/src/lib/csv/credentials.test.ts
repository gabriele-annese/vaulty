import { describe, expect, it } from 'vitest';
import type { VaultItemContent } from '#lib/api/vault-shared.ts';
import { parseCsv } from './csv.ts';
import {
	analyzeCsv,
	credentialsToCsv,
	credentialsToRows,
	detectFormat,
	EXPORT_HEADER,
	guessMapping,
	rowsToCredentials
} from './credentials.ts';

// Intestazioni reali, copiate da export veri. Se un giorno un browser le cambia, è QUI che
// il test deve fallire — non nella UI di import di un utente.
const HEADER = {
	chrome: 'name,url,username,password,note',
	firefox: '"url","username","password","httpRealm","formActionOrigin","guid","timeCreated","timeLastUsed","timePasswordChanged"',
	bitwarden: 'folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp',
	lastpass: 'url,username,password,totp,extra,name,grouping,fav',
	keepass: '"Account","Login Name","Password","Web Site","Comments"',
	onepassword: 'Title,Url,Username,Password,Notes,Type',
	vaulty: EXPORT_HEADER.join(',')
};

describe('detectFormat', () => {
	it.each(Object.entries(HEADER))('riconosce %s', (atteso, header) => {
		const format = detectFormat(parseCsv(header)[0]);
		expect(format).not.toBeNull();
		expect(format!.id).toBe(atteso === 'onepassword' ? '1password' : atteso);
	});

	it('non riconosce un’intestazione sconosciuta', () => {
		expect(detectFormat(['pippo', 'pluto'])).toBeNull();
	});

	it('riconosce Vaulty prima di Chrome: il nostro export è quello di Chrome più cartella e tag', () => {
		// Se l'ordine dei formati noti si invertisse, un re-import di un nostro export
		// perderebbe cartelle e tag senza dire niente.
		expect(detectFormat(parseCsv(HEADER.vaulty)[0])!.id).toBe('vaulty');
	});
});

describe('analyzeCsv', () => {
	it('importa un export di Chrome', () => {
		const csv = `${HEADER.chrome}
Google,https://accounts.google.com/signin,mario@esempio.it,segreta1,la mia nota
GitHub,https://github.com/login,mariorossi,segreta2,`;
		const a = analyzeCsv(csv);
		expect(a.format!.id).toBe('chrome');
		expect(a.items).toEqual([
			{
				title: 'Google',
				url: 'https://accounts.google.com/signin',
				username: 'mario@esempio.it',
				password: 'segreta1',
				note: 'la mia nota',
				folder: '',
				tags: []
			},
			{
				title: 'GitHub',
				url: 'https://github.com/login',
				username: 'mariorossi',
				password: 'segreta2',
				note: '',
				folder: '',
				tags: []
			}
		]);
		expect(a.skipped).toEqual([]);
		expect(a.ignoredColumns).toEqual([]);
	});

	it('importa un export di Firefox ricavando il titolo dall’host: Firefox non esporta nomi', () => {
		const csv = `${HEADER.firefox}
"https://accounts.google.com","mario@esempio.it","segreta","","https://accounts.google.com","{guid}","1700000000000","1700000000000","1700000000000"`;
		const a = analyzeCsv(csv);
		expect(a.format!.id).toBe('firefox');
		expect(a.items[0].title).toBe('accounts.google.com');
		expect(a.items[0].password).toBe('segreta');
		// Le colonne tecniche di Firefox non finiscono da nessuna parte, ma vengono dichiarate.
		expect(a.ignoredColumns).toContain('guid');
	});

	it('importa un export di Bitwarden e dichiara la colonna TOTP fra quelle ignorate', () => {
		const csv = `${HEADER.bitwarden}
Lavoro,,login,Acme,nota interna,,,https://acme.example/login,mario,segreta,JBSWY3DPEHPK3PXP`;
		const a = analyzeCsv(csv);
		expect(a.format!.id).toBe('bitwarden');
		expect(a.items[0]).toMatchObject({
			title: 'Acme',
			username: 'mario',
			password: 'segreta',
			url: 'https://acme.example/login',
			note: 'nota interna',
			folder: 'Lavoro'
		});
		// Vaulty non ha il 2FA: la colonna non viene persa in silenzio, viene dichiarata.
		expect(a.ignoredColumns).toContain('login_totp');
	});

	it('scarta una nota sicura di Bitwarden dicendo perché', () => {
		const csv = `${HEADER.bitwarden}
,,note,Appunti,solo testo,,,,,,`;
		const a = analyzeCsv(csv);
		expect(a.items).toEqual([]);
		expect(a.skipped).toEqual([
			{ line: 2, reason: 'nessuna password, nessun URL e nessun nome utente' }
		]);
	});

	it('importa un export di LastPass mappando extra→nota e grouping→cartella', () => {
		const csv = `${HEADER.lastpass}
https://acme.example,mario,segreta,,appunti vari,Acme,Lavoro,0`;
		const a = analyzeCsv(csv);
		expect(a.format!.id).toBe('lastpass');
		expect(a.items[0]).toMatchObject({ note: 'appunti vari', folder: 'Lavoro', title: 'Acme' });
	});

	it('legge un CSV separato da punto e virgola', () => {
		const csv = 'name;url;username;password;note\nAcme;https://acme.example;mario;segreta;';
		const a = analyzeCsv(csv);
		expect(a.delimiter).toBe(';');
		expect(a.items[0].password).toBe('segreta');
	});

	it('propone una mappatura anche per un’intestazione sconosciuta ma con parole ovvie', () => {
		const csv = 'Sito,Utente,Parola chiave\nAcme,mario,segreta';
		const a = analyzeCsv(csv);
		expect(a.format).toBeNull();
		expect(a.items[0]).toMatchObject({ title: 'Acme', username: 'mario', password: 'segreta' });
	});

	it('lascia tutto da mappare quando nessuna parola è riconoscibile', () => {
		const mapping = guessMapping(['aaa', 'bbb']);
		expect(Object.values(mapping).every((v) => v === null)).toBe(true);
	});

	it('rifiuta un file vuoto', () => {
		expect(() => analyzeCsv('')).toThrow('Il file è vuoto.');
	});
});

describe('rowsToCredentials', () => {
	const header = ['name', 'url', 'username', 'password', 'note', 'folder', 'tags'];
	const mapping = { title: 0, url: 1, username: 2, password: 3, note: 4, folder: 5, tags: 6 };

	it('divide i tag sulla virgola, che un tag non può contenere', () => {
		const { items } = rowsToCredentials(
			header,
			[['Acme', '', 'mario', 'segreta', '', '', 'lavoro, urgente ,']],
			mapping
		);
		expect(items[0].tags).toEqual(['lavoro', 'urgente']);
	});

	it('numera le righe scartate come le conta l’utente nel file, intestazione compresa', () => {
		const { skipped } = rowsToCredentials(
			header,
			[
				['Acme', '', 'mario', 'segreta', '', '', ''],
				['Vuota', '', '', '', '', '', '']
			],
			mapping
		);
		expect(skipped).toEqual([{ line: 3, reason: 'nessuna password, nessun URL e nessun nome utente' }]);
	});

	it('tiene una credenziale con la sola password, senza nome utente né URL', () => {
		// Permissività già in uso per il testo libero e dichiarata in D37.
		const { items } = rowsToCredentials(header, [['Wi-Fi', '', '', 'segreta', '', '', '']], mapping);
		expect(items).toHaveLength(1);
		expect(items[0].title).toBe('Wi-Fi');
	});

	it('ricava il titolo dall’URL intero quando l’URL non è analizzabile', () => {
		const { items } = rowsToCredentials(header, [['', 'acme.example/login', '', 'p', '', '', '']], mapping);
		expect(items[0].title).toBe('acme.example/login');
	});

	it('non dichiara ignorata una colonna vuota in tutte le righe', () => {
		const { ignoredColumns } = rowsToCredentials(
			['name', 'password', 'totp'],
			[['Acme', 'segreta', '']],
			{ ...mapping, title: 0, password: 1, url: null, username: null, note: null, folder: null, tags: null }
		);
		expect(ignoredColumns).toEqual([]);
	});

	it('tollera una riga più corta dell’intestazione', () => {
		const { items } = rowsToCredentials(header, [['Acme', 'https://acme.example']], mapping);
		expect(items[0]).toMatchObject({ title: 'Acme', password: '', username: '' });
	});
});

describe('export', () => {
	const items: VaultItemContent[] = [
		{
			t: 'credential',
			title: 'Acme',
			username: 'mario',
			password: 'segreta',
			url: 'https://acme.example',
			note: 'nota con, virgola',
			folderId: 'f1',
			tags: ['lavoro', 'urgente']
		},
		{ t: 'text', title: 'Appunto', d: 'non è una credenziale' },
		{ t: 'folders', tree: [] }
	];

	it('esporta solo le credenziali, mai testi, file o il registro cartelle', () => {
		const rows = credentialsToRows(items, () => 'Lavoro');
		expect(rows).toHaveLength(2); // intestazione + una credenziale
		expect(rows[0]).toEqual(EXPORT_HEADER);
		expect(rows[1]).toEqual([
			'Acme',
			'https://acme.example',
			'mario',
			'segreta',
			'nota con, virgola',
			'Lavoro',
			'lavoro,urgente'
		]);
	});

	it('le prime cinque colonne sono quelle di Chrome, nello stesso ordine', () => {
		expect(EXPORT_HEADER.slice(0, 5)).toEqual(['name', 'url', 'username', 'password', 'note']);
		expect(detectFormat(parseCsv(HEADER.chrome)[0])!.id).toBe('chrome');
	});

	it('un export di Vaulty si rilegge in Vaulty senza perdere nulla', () => {
		const csv = credentialsToCsv(items, () => 'Lavoro');
		const a = analyzeCsv(csv);
		expect(a.format!.id).toBe('vaulty');
		expect(a.items).toEqual([
			{
				title: 'Acme',
				url: 'https://acme.example',
				username: 'mario',
				password: 'segreta',
				note: 'nota con, virgola',
				folder: 'Lavoro',
				tags: ['lavoro', 'urgente']
			}
		]);
	});

	it('una credenziale senza nota esce con la cella vuota, non con "undefined"', () => {
		const rows = credentialsToRows([
			{ t: 'credential', title: 'x', username: '', password: 'p', url: '' }
		]);
		expect(rows[1][4]).toBe('');
	});
});
