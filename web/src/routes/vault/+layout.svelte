<script lang="ts">
	// Il "gate" di sblocco del vault, condiviso tra vault personale e aziendale: finché
	// vaultKeys.isUnlocked è false, questo componente mostra il flusso di sblocco invece
	// delle pagine figlie — nessuna rotta sotto /vault può mai renderizzare contenuto reale
	// prima che la chiave privata dell'utente sia stata decifrata in memoria.
	//
	// Nota: qui si sblocca SOLO l'identità dell'utente e, di conseguenza, il vault
	// PERSONALE (bootstrap o recupero della sua chiave). Lo sblocco del vault AZIENDALE è
	// deliberatamente fuori da questo gate: non tutti gli utenti sono membri aziendali, e
	// forzare quella chiamata di rete anche per chi non lo è non avrebbe senso — accade
	// lazy, dentro routes/vault/aziendale/ (Task D), quando e se l'utente ci entra.
	import {
		decryptPrivateKey,
		encryptPrivateKey,
		generateIdentityKeyPair,
		unwrapVaultKey,
		wrapVaultKey
	} from '#lib/crypto/vault.ts';
	import { b64urlDecode, b64urlEncode, DecryptionError, generateKey } from '#lib/crypto/crypto.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import { getIdentity, putIdentity } from '#lib/api/identity.ts';
	import { getPersonalKey, getPersonalVaultStatus, putPersonalKey } from '#lib/api/vault-personal.ts';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	type Phase = 'loading' | 'create' | 'unlock' | 'error';
	let phase = $state<Phase>('loading');
	let busy = $state(false);
	let errorMsg = $state<string | null>(null);

	// Form "primo accesso" (nessuna identità impostata: GET /api/me/identity → 404).
	let newPassphrase = $state('');
	let newPassphraseConfirm = $state('');

	// Form "sblocco" (identità già impostata: serve solo la passphrase per decifrarla).
	let unlockPassphrase = $state('');

	// Non un misuratore di robustezza complesso, solo una soglia minima ragionevole: il
	// vero bene protetto è la chiave privata (vedi VAULT_FORMAT.md, parametri Argon2id),
	// una soglia di lunghezza è già un buon filtro contro gli errori più comuni.
	const MIN_PASSPHRASE_LENGTH = 12;

	// Se il vault è già sbloccato (es. il componente si rimonta restando nella sottoalbero
	// /vault) non ha senso rifare la verifica dell'identità: {@render children()} sotto la
	// mostra comunque, a prescindere da `phase`.
	if (!vaultKeys.isUnlocked) checkIdentity();

	async function checkIdentity() {
		phase = 'loading';
		errorMsg = null;
		try {
			const identity = await getIdentity();
			phase = identity ? 'unlock' : 'create';
		} catch (err) {
			console.error('gate del vault: controllo identità fallito', err);
			errorMsg = 'Non è stato possibile verificare la tua identità. Riprova più tardi.';
			phase = 'error';
		}
	}

	/**
	 * Dopo aver ottenuto la chiave privata (appena generata o appena decifrata), risolve la
	 * chiave del vault personale: se non è mai stata inizializzata (key_version 0 — vedi
	 * getPersonalVaultStatus) la genera e la mette al sicuro per l'utente stesso, altrimenti
	 * recupera e decifra la propria copia già salvata. Condiviso dai due rami del gate
	 * (primo accesso e sblocco) perché la logica è identica — il caso "key_version 0" è il
	 * percorso comune al primo accesso, ma resta possibile anche dopo (es. una race tra due
	 * tab allo stesso primissimo sblocco), quindi lo gestiamo qui una volta per tutte.
	 */
	async function ensurePersonalVaultKey(privateKey: Uint8Array, publicKey: Uint8Array) {
		const status = await getPersonalVaultStatus();
		if (status.keyVersion === 0) {
			const newVaultKey = generateKey();
			const wrapped = await wrapVaultKey(newVaultKey, publicKey);
			await putPersonalKey(wrapped);
			vaultKeys.personalVaultKey = newVaultKey;
			return;
		}
		const k = await getPersonalKey();
		if (k) {
			vaultKeys.personalVaultKey = await unwrapVaultKey(k.wrappedKey, privateKey);
		}
		// k === null con key_version > 0 non dovrebbe succedere (anomalia server-side, vedi
		// il commento su getPersonalKey in internal/vault/personal.go): non blocchiamo lo
		// sblocco per questo, la pagina del vault personale mostrerà semplicemente che non
		// può leggere nulla — non è compito di questo gate inventare un recupero.
	}

	async function submitCreate() {
		errorMsg = null;
		if (newPassphrase.length < MIN_PASSPHRASE_LENGTH) {
			errorMsg = `La passphrase deve avere almeno ${MIN_PASSPHRASE_LENGTH} caratteri.`;
			return;
		}
		if (newPassphrase !== newPassphraseConfirm) {
			errorMsg = 'Le due passphrase non coincidono.';
			return;
		}
		busy = true;
		try {
			const { publicKey, privateKey } = await generateIdentityKeyPair();
			const pk1 = await encryptPrivateKey(privateKey, newPassphrase);
			await putIdentity(b64urlEncode(publicKey), pk1);
			// BUG corretto qui (segnalato dall'utente: "appena creo la passphrase non
			// riesco a creare nulla, dopo un refresh funziona"): vaultKeys.isUnlocked
			// dipende SOLO da identityPrivateKey (vedi vault-keys.svelte.ts) — se lo
			// impostassimo PRIMA di ensurePersonalVaultKey, {@render children()} monterebbe
			// subito routes/vault/personale/+page.svelte, il cui onMount chiama GET
			// /api/vault/personal in corsa con la PUT di bootstrap della chiave fatta qui
			// sotto. Se quella GET vince la corsa, la pagina figlia mette in cache per
			// sempre key_version=0 (letto una sola volta in onMount, mai più aggiornato),
			// e ogni creazione fallisce silenziosamente finché non si ricarica la pagina.
			// Impostando identityPrivateKey/PublicKey solo DOPO che ensurePersonalVaultKey
			// è completamente risolta, la pagina figlia non monta finché la chiave del
			// vault personale non esiste già lato server: la sua GET vede sempre la
			// versione corretta, mai più la corsa.
			await ensurePersonalVaultKey(privateKey, publicKey);
			vaultKeys.identityPrivateKey = privateKey;
			vaultKeys.identityPublicKey = publicKey;
			newPassphrase = '';
			newPassphraseConfirm = '';
		} catch (err) {
			console.error('gate del vault: creazione della chiave di sblocco fallita', err);
			errorMsg = 'Non è stato possibile creare la tua chiave di sblocco. Riprova più tardi.';
			vaultKeys.lock();
		} finally {
			busy = false;
		}
	}

	async function submitUnlock() {
		errorMsg = null;
		busy = true;
		try {
			const identity = await getIdentity();
			if (!identity) {
				// Sparita tra il controllo iniziale e ora (caso limite): ripartiamo da capo
				// invece di procedere con dati inconsistenti.
				await checkIdentity();
				return;
			}
			let privateKey: Uint8Array;
			try {
				privateKey = await decryptPrivateKey(identity.encryptedPrivateKey, unlockPassphrase);
			} catch (err) {
				if (err instanceof DecryptionError) {
					errorMsg = 'Passphrase errata.';
					return;
				}
				throw err;
			}
			const publicKey = b64urlDecode(identity.publicKey);
			// Stesso ordine, stesso motivo del ramo "create" sopra: isUnlocked non deve
			// diventare vero (montando le pagine figlie) prima che ensurePersonalVaultKey
			// sia completamente risolta.
			await ensurePersonalVaultKey(privateKey, publicKey);
			vaultKeys.identityPrivateKey = privateKey;
			vaultKeys.identityPublicKey = publicKey;
			unlockPassphrase = '';
		} catch (err) {
			console.error('gate del vault: sblocco fallito', err);
			errorMsg = 'Non è stato possibile sbloccare il vault. Riprova più tardi.';
			vaultKeys.lock();
		} finally {
			busy = false;
		}
	}
</script>

{#if vaultKeys.isUnlocked}
	{@render children()}
{:else}
	<!-- Il gate della passphrase: l'unico punto dell'app in cui il vault passa da bloccato a
	     sbloccato. Il tema dice che il lime marca ciò che è vivo, quindi qui il lime sta solo
	     sull'azione che sblocca — e l'indicatore in alto dice, senza colore da solo, da che
	     parte della soglia si è.

	     Niente nuvola di punti dietro il modulo: è un divieto esplicito di Vantage, e qui
	     servirebbe solo a distrarre da tre campi password. -->
	<div class="flex min-h-[62vh] items-center justify-center">
		<Ticks padding="lg" class="w-full max-w-md">
			{#if phase === 'loading'}
				<div class="flex flex-col items-center gap-3 py-6 text-center" role="status">
					<LoaderCircleIcon class="text-muted-foreground size-6 animate-spin" />
					<p class="text-muted-foreground text-sm">Verifica della tua identità in corso…</p>
				</div>
			{:else if phase === 'error'}
				<div class="flex flex-col gap-5">
					<h1 class="text-section">Qualcosa non ha funzionato</h1>
					{#if errorMsg}
						<Alert variant="destructive"><AlertDescription>{errorMsg}</AlertDescription></Alert>
					{/if}
					<div><Button onclick={checkIdentity}>Riprova</Button></div>
				</div>
			{:else if phase === 'create'}
				<form
					class="flex flex-col gap-5"
					onsubmit={(e) => {
						e.preventDefault();
						submitCreate();
					}}
				>
					<div class="flex flex-col gap-2">
						<span class="text-muted-foreground flex items-center gap-2 text-sm">
							<LiveDot on={false} label="Stato del vault:" />
							nessuna chiave ancora
						</span>
						<h1 class="text-section">Crea la tua chiave di sblocco</h1>
						<p class="text-muted-foreground text-sm">
							È la prima volta che apri il vault: scegli una passphrase che userai ogni volta
							per sbloccarlo su questo o altri dispositivi. Nessuno, nemmeno chi gestisce il
							server, può recuperarla per te se la perdi.
						</p>
					</div>

					<div class="flex flex-col gap-1.5">
						<Label for="new-passphrase">Passphrase</Label>
						<Input
							id="new-passphrase"
							type="password"
							autocomplete="new-password"
							bind:value={newPassphrase}
							disabled={busy}
							placeholder="Almeno {MIN_PASSPHRASE_LENGTH} caratteri"
						/>
					</div>
					<div class="flex flex-col gap-1.5">
						<Label for="new-passphrase-confirm">Conferma passphrase</Label>
						<Input
							id="new-passphrase-confirm"
							type="password"
							autocomplete="new-password"
							bind:value={newPassphraseConfirm}
							disabled={busy}
						/>
					</div>
					{#if errorMsg}
						<Alert variant="destructive"><AlertDescription>{errorMsg}</AlertDescription></Alert>
					{/if}
					<Button type="submit" class="w-full" disabled={busy}>
						{#if busy}
							<LoaderCircleIcon class="animate-spin" />
						{/if}
						Crea e sblocca il vault
					</Button>
				</form>
			{:else}
				<form
					class="flex flex-col gap-5"
					onsubmit={(e) => {
						e.preventDefault();
						submitUnlock();
					}}
				>
					<div class="flex flex-col gap-2">
						<span class="text-muted-foreground flex items-center gap-2 text-sm">
							<LiveDot on={false} label="Stato del vault:" />
							bloccato
						</span>
						<h1 class="text-section">Sblocca il tuo vault</h1>
						<p class="text-muted-foreground text-sm">
							Inserisci la tua passphrase per continuare.
						</p>
					</div>

					<div class="flex flex-col gap-1.5">
						<Label for="unlock-passphrase">Passphrase</Label>
						<Input
							id="unlock-passphrase"
							type="password"
							autocomplete="current-password"
							autofocus
							bind:value={unlockPassphrase}
							disabled={busy}
						/>
					</div>
					{#if errorMsg}
						<Alert variant="destructive"><AlertDescription>{errorMsg}</AlertDescription></Alert>
					{/if}
					<Button type="submit" class="w-full" disabled={busy}>
						{#if busy}
							<LoaderCircleIcon class="animate-spin" />
						{/if}
						Sblocca
					</Button>
				</form>
			{/if}
		</Ticks>
	</div>
{/if}
