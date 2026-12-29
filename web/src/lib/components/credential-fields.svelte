<script lang="ts">
	// I campi di una credenziale già decifrata, con rivelazione della password e copia per
	// campo. Estratto da vault/item-view-dialog.svelte quando la stessa cosa è servita anche a
	// routes/s/[id] (D41): chi riceve una credenziale condivisa deve vederla esattamente come
	// la vede chi ce l'ha nel vault, e scriverla due volte avrebbe significato due comportamenti
	// destinati a divergere.
	//
	// Sta in components/ e non in components/vault/ apposta: la pagina pubblica di un link non
	// ha niente a che fare con un vault.
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { toast } from 'svelte-sonner';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import CheckIcon from '@lucide/svelte/icons/check';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import EyeOffIcon from '@lucide/svelte/icons/eye-off';
	import ExternalLinkIcon from '@lucide/svelte/icons/external-link';

	interface Props {
		username: string;
		password: string;
		url: string;
		note?: string;
		/** Prefisso degli id degli elementi, per non collidere quando se ne mostrano più d'uno. */
		idPrefix?: string;
	}

	let { username, password, url, note = '', idPrefix = 'cred' }: Props = $props();

	type Field = 'username' | 'password' | 'url' | 'note';

	// Quale campo ha appena mostrato "Copiato": al più uno alla volta.
	let copiedField = $state<Field | null>(null);
	let showPassword = $state(false);

	// Lunghezza FISSA, non `password.length`: una maschera che cresce con la password reale ne
	// rivela la lunghezza a chiunque guardi lo schermo.
	const PASSWORD_MASK = '•'.repeat(12);

	// Se cambia la credenziale mostrata (stesso componente riusato per una voce diversa di una
	// raccolta), la password non deve restare "scoperta" da quella precedente.
	$effect(() => {
		void username;
		void password;
		showPassword = false;
		copiedField = null;
	});

	async function copyText(text: string, field: Field) {
		try {
			await navigator.clipboard.writeText(text);
		} catch {
			// Appunti non disponibili: non è fatale, il testo resta leggibile e selezionabile.
		}
		copiedField = field;
		toast.success('Contenuto copiato.');
		setTimeout(() => {
			if (copiedField === field) copiedField = null;
		}, 2000);
	}
</script>

<div class="flex flex-col gap-4">
	{#if username}
		<div class="flex flex-col gap-1.5">
			<Label for="{idPrefix}-username">Nome utente</Label>
			<div class="flex gap-2">
				<p
					id="{idPrefix}-username"
					class="bg-card border-border rounded-card min-w-0 flex-1 border px-3 py-1.5 text-sm wrap-anywhere"
				>
					{username}
				</p>
				<Button
					type="button"
					variant="outline"
					size="icon"
					aria-label="Copia nome utente"
					onclick={() => copyText(username, 'username')}
				>
					{#if copiedField === 'username'}
						<CheckIcon />
					{:else}
						<CopyIcon />
					{/if}
				</Button>
			</div>
		</div>
	{/if}

	{#if password}
		<div class="flex flex-col gap-1.5">
			<Label for="{idPrefix}-password">Password</Label>
			<div class="flex gap-2">
				<!-- Monospace per scelta, non per decorazione: in una password "l", "1" e "I" si
				     distinguono solo con un carattere a larghezza fissa. -->
				<p
					id="{idPrefix}-password"
					class="bg-card border-border rounded-card min-w-0 flex-1 border px-3 py-1.5 font-mono text-sm wrap-anywhere"
				>
					{showPassword ? password : PASSWORD_MASK}
				</p>
				<Button
					type="button"
					variant="outline"
					size="icon"
					aria-label={showPassword ? 'Nascondi la password' : 'Mostra la password'}
					onclick={() => (showPassword = !showPassword)}
				>
					{#if showPassword}
						<EyeOffIcon />
					{:else}
						<EyeIcon />
					{/if}
				</Button>
				<Button
					type="button"
					variant="outline"
					size="icon"
					aria-label="Copia password"
					onclick={() => copyText(password, 'password')}
				>
					{#if copiedField === 'password'}
						<CheckIcon />
					{:else}
						<CopyIcon />
					{/if}
				</Button>
			</div>
		</div>
	{/if}

	{#if url}
		<div class="flex flex-col gap-1.5">
			<Label for="{idPrefix}-url">URL</Label>
			<div class="flex gap-2">
				<a
					id="{idPrefix}-url"
					href={url}
					target="_blank"
					rel="noopener noreferrer"
					class="bg-card border-border text-primary rounded-card flex min-w-0 flex-1 items-start gap-1.5 border px-3 py-1.5 text-sm underline-offset-4 hover:underline"
				>
					<ExternalLinkIcon class="mt-0.5 size-3.5 shrink-0" />
					<span class="min-w-0 wrap-anywhere">{url}</span>
				</a>
				<Button
					type="button"
					variant="outline"
					size="icon"
					aria-label="Copia URL"
					onclick={() => copyText(url, 'url')}
				>
					{#if copiedField === 'url'}
						<CheckIcon />
					{:else}
						<CopyIcon />
					{/if}
				</Button>
			</div>
		</div>
	{/if}

	{#if note}
		<div class="flex flex-col gap-1.5">
			<Label for="{idPrefix}-note">Nota</Label>
			<div class="flex gap-2">
				<p
					id="{idPrefix}-note"
					class="bg-card border-border rounded-card min-w-0 flex-1 border px-3 py-1.5 text-sm break-words whitespace-pre-wrap"
				>
					{note}
				</p>
				<Button
					type="button"
					variant="outline"
					size="icon"
					aria-label="Copia la nota"
					onclick={() => copyText(note, 'note')}
				>
					{#if copiedField === 'note'}
						<CheckIcon />
					{:else}
						<CopyIcon />
					{/if}
				</Button>
			</div>
		</div>
	{/if}

	{#if !username && !password && !url && !note}
		<p class="text-muted-foreground text-sm">Nessun dato oltre al titolo.</p>
	{/if}
</div>
