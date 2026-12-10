// Guardia di sessione per /condividi: creare un segreto richiede sempre un utente autenticato
// (D10, .plan/DECISIONS.md — vedi anche internal/api/secrets.go, dove Options.Sessions è
// obbligatorio lato server). Qui replichiamo la stessa garanzia lato client, così chi non ha
// effettuato il login viene rimandato al login invece di vedere un form che poi fallirebbe
// con un 401 al momento di condividere.
import { redirect } from '@sveltejs/kit';
import { session } from '#lib/state/session.svelte.ts';

export async function load() {
	// ensureLoaded interroga GET /api/me una sola volta (anche se più rotte la richiamano):
	// qui ci interessa solo aspettare che session.status non sia più 'unknown'.
	await session.ensureLoaded();

	if (session.status !== 'authenticated') {
		throw redirect(302, '/login');
	}
}
