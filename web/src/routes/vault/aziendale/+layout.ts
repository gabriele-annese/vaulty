// Guardia aggiuntiva per /vault/aziendale: oltre alla sessione autenticata e al vault
// sbloccato (già garantiti da /vault/+layout.ts e dal gate del layout padre, sopra questo
// nell'albero delle rotte — qui arriviamo solo se vaultKeys.isUnlocked è già vero), questa
// sezione richiede anche l'appartenenza al vault aziendale.
//
// Non è solo "nascosta dalla navigazione" (compito del link di navigazione, altrove): un
// utente che digitasse l'URL a mano non deve vedere QUESTA pagina nemmeno per errore —
// stesso principio del backend (RequireCompanyMember in internal/vault/company.go),
// applicato anche lato client come difesa in profondità. La vera autorizzazione resta
// sempre quella del server: ogni rotta /api/vault/company/… la richiede comunque, quindi un
// client modificato non otterrebbe nulla saltando questa guardia — qui serve solo a non
// mostrare un'interfaccia che fallirebbe con 404 a ogni chiamata.
import { redirect, error } from '@sveltejs/kit';
import { session } from '#lib/state/session.svelte.ts';

export async function load() {
	await session.ensureLoaded();

	if (session.status !== 'authenticated') {
		throw redirect(302, '/login');
	}
	if (!session.user?.is_company_member) {
		throw error(404, 'Pagina non trovata');
	}
}
