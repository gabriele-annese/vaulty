// Guardia di sessione per /vault: ogni rotta sotto /vault richiede un utente autenticato
// (stesso principio di routes/condividi/+layout.ts) — lo sblocco crittografico del vault
// (chiave privata decifrata in memoria) è un requisito ULTERIORE, gestito separatamente dal
// "gate" in questo stesso +layout.svelte, non qui: qui si verifica solo la sessione.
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
