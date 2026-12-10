// Guardia di sessione per /impostazioni: stessa logica identica di condividi/+layout.ts
// (Task A) — vedi quel file per il commento completo. Account e cambio passphrase hanno
// senso solo per un utente già autenticato.
import { redirect } from '@sveltejs/kit';
import { session } from '#lib/state/session.svelte.ts';

export async function load() {
	await session.ensureLoaded();

	if (session.status !== 'authenticated') {
		throw redirect(302, '/login');
	}
}
