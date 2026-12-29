<script lang="ts">
	// Dialogo di visualizzazione di un elemento del vault già decifrato: estratto perché era
	// duplicato byte-per-byte tra routes/vault/personale/+page.svelte e
	// routes/vault/aziendale/+page.svelte, e qui si aggiunge una funzionalità (copia negli
	// appunti) che altrimenti andrebbe scritta due volte. Componente "muto" come ItemForm e
	// ConfirmDialog: nessuna decifratura, nessun vaultId — chi lo usa decifra e passa già il
	// contenuto in chiaro, questo componente si limita a mostrarlo.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import { Badge } from '#lib/components/ui/badge/index.ts';
	import { toast } from 'svelte-sonner';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import CheckIcon from '@lucide/svelte/icons/check';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import Share2Icon from '@lucide/svelte/icons/share-2';
	import CredentialFields from '#lib/components/credential-fields.svelte';
	import type { VaultItemContent } from '#lib/api/vault-shared.ts';

	interface Props {
		open: boolean;
		title: string;
		/** `null` mentre la decifratura è in corso. */
		content: VaultItemContent | null;
		fileUrl: string | null;
		error: string | null;
		/** Percorso della cartella di provenienza, mostrato solo quando si arriva da un risultato di ricerca globale. */
		pathLabel?: string;
		/**
		 * Condivisione con link temporaneo (D41). Opzionale: un dialogo che non la riceve non
		 * mostra il pulsante — è così che il chiamante decide se la condivisione è disponibile,
		 * senza che questo componente sappia nulla di vault o di permessi.
		 */
		onShare?: () => void;
		onClose: () => void;
	}

	let { open = $bindable(), title, content, fileUrl, error, pathLabel, onShare, onClose }: Props =
		$props();

	// Resta un solo pulsante copia qui: quello del testo libero. I campi di una credenziale
	// (copia per campo, rivelazione della password, maschera a lunghezza fissa) vivono in
	// CredentialFields, condiviso con la pagina pubblica di un link condiviso (D41).
	let copiedField = $state<'content' | null>(null);

	// Il componente resta montato tra un'apertura e l'altra (stesso pattern di ItemForm):
	// senza questo, "Copiato" resterebbe acceso riaprendo un altro elemento.
	$effect(() => {
		if (!open) return;
		copiedField = null;
	});

	// Stesso identico pattern già funzionante in condividi/+page.svelte::copiaLink: scambio
	// Copy→Check per 2s, toast di conferma, navigator.clipboard best-effort (un fallimento
	// non è fatale, il testo resta comunque leggibile/selezionabile a schermo).
	async function copyText(text: string, field: 'content') {
		try {
			await navigator.clipboard.writeText(text);
		} catch {
			// non fatale, vedi sopra
		}
		copiedField = field;
		toast.success('Contenuto copiato.');
		setTimeout(() => {
			if (copiedField === field) copiedField = null;
		}, 2000);
	}
</script>

<Dialog.Root bind:open onOpenChange={(o) => { if (!o) onClose(); }}>
	<!-- Il dettaglio è l'unico dialogo che mostra valori lunghi e non modificabili (un URL
	     intero, una password, una nota): su desktop si allarga invece di comprimerli, mentre
	     ogni altro dialogo resta alla misura predefinita. docs/DESIGN.md: "a schermi larghi
	     crescono i margini, non la misura" governa .app-container, non i modali. -->
	<Dialog.Content class="sm:max-w-lg lg:max-w-2xl">
		<Dialog.Header>
			{#if pathLabel}
				<p class="text-muted-foreground text-xs">{pathLabel}</p>
			{/if}
			<Dialog.Title>{title}</Dialog.Title>
		</Dialog.Header>

		{#if content && content.t !== 'folders' && content.tags && content.tags.length > 0}
			<div class="flex flex-wrap gap-1">
				{#each content.tags as tag (tag)}
					<Badge variant="secondary">{tag}</Badge>
				{/each}
			</div>
		{/if}

		{#if error}
			<Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>
		{:else if content === null}
			<div class="flex items-center justify-center gap-2 py-6 text-sm text-muted-foreground">
				<LoaderCircleIcon class="size-4 animate-spin" />
				Decifratura in corso…
			</div>
		{:else if content.t === 'text'}
			<div class="flex flex-col gap-2">
				<pre class="bg-card border-border rounded-card max-h-96 overflow-auto border p-3 font-mono text-sm break-words whitespace-pre-wrap">{content.d}</pre>
				<Button
					type="button"
					variant="outline"
					size="sm"
					class="self-start"
					onclick={() => copyText(content.d, 'content')}
				>
					{#if copiedField === 'content'}
						<CheckIcon />
						Copiato
					{:else}
						<CopyIcon />
						Copia
					{/if}
				</Button>
			</div>
		{:else if content.t === 'file' && fileUrl}
			<p class="text-sm">
				<a href={fileUrl} download={content.n} class="text-primary underline underline-offset-4">
					Scarica {content.n}
				</a>
			</p>
		{:else if content.t === 'credential'}
			<CredentialFields
				username={content.username}
				password={content.password}
				url={content.url}
				note={content.note ?? ''}
			/>
		{/if}

		<Dialog.Footer>
			<Button variant="outline" onclick={onClose}>Chiudi</Button>
			{#if onShare && content && content.t !== 'folders'}
				<Button onclick={onShare}>
					<Share2Icon />
					Condividi
				</Button>
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
