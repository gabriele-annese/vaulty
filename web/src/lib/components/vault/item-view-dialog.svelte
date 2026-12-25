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
	import { Label } from '#lib/components/ui/label/index.ts';
	import { toast } from 'svelte-sonner';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import CheckIcon from '@lucide/svelte/icons/check';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import EyeOffIcon from '@lucide/svelte/icons/eye-off';
	import ExternalLinkIcon from '@lucide/svelte/icons/external-link';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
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
		onClose: () => void;
	}

	let { open = $bindable(), title, content, fileUrl, error, pathLabel, onClose }: Props = $props();

	// Quale campo ha appena mostrato "Copiato" (al più uno alla volta: una credenziale ha
	// fino a 3 pulsanti copia distinti — nome utente/password/URL — ma un solo testo
	// semplice ne ha solo uno). `null` = nessuno, o il timeout di 2s è già scaduto.
	let copiedField = $state<'content' | 'username' | 'password' | 'url' | null>(null);
	let showPassword = $state(false);

	// Il componente resta montato tra un'apertura e l'altra (stesso pattern di ItemForm):
	// senza questo, aprire un secondo elemento dopo aver rivelato la password del primo
	// mostrerebbe quella nuova già "scoperta" per errore.
	$effect(() => {
		if (!open) return;
		showPassword = false;
		copiedField = null;
	});

	// Stesso identico pattern già funzionante in condividi/+page.svelte::copiaLink: scambio
	// Copy→Check per 2s, toast di conferma, navigator.clipboard best-effort (un fallimento
	// non è fatale, il testo resta comunque leggibile/selezionabile a schermo).
	async function copyText(text: string, field: 'content' | 'username' | 'password' | 'url') {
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
	<Dialog.Content>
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
				<pre class="bg-card border-border rounded-card max-h-96 overflow-auto border p-3 font-mono text-sm whitespace-pre-wrap">{content.d}</pre>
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
			<div class="flex flex-col gap-4">
				{#if content.username}
					<div class="flex flex-col gap-1.5">
						<Label>Nome utente</Label>
						<div class="flex gap-2">
							<p class="bg-card border-border rounded-card flex-1 truncate border px-3 py-1.5 text-sm">{content.username}</p>
							<Button
								type="button"
								variant="outline"
								size="icon"
								aria-label="Copia nome utente"
								onclick={() => copyText(content.username, 'username')}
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

				{#if content.password}
					<div class="flex flex-col gap-1.5">
						<Label>Password</Label>
						<div class="flex gap-2">
							<p class="bg-card border-border rounded-card flex-1 truncate border px-3 py-1.5 font-mono text-sm">
								{showPassword ? content.password : '•'.repeat(Math.max(8, content.password.length))}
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
								onclick={() => copyText(content.password, 'password')}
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

				{#if content.url}
					<div class="flex flex-col gap-1.5">
						<Label>URL</Label>
						<div class="flex gap-2">
							<a
								href={content.url}
								target="_blank"
								rel="noopener noreferrer"
								class="bg-card border-border text-primary rounded-card flex flex-1 items-center gap-1.5 truncate border px-3 py-1.5 text-sm underline-offset-4 hover:underline"
							>
								<ExternalLinkIcon class="size-3.5 shrink-0" />
								<span class="truncate">{content.url}</span>
							</a>
							<Button
								type="button"
								variant="outline"
								size="icon"
								aria-label="Copia URL"
								onclick={() => copyText(content.url, 'url')}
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

				{#if !content.username && !content.password && !content.url}
					<p class="text-muted-foreground text-sm">Nessun dato oltre al titolo.</p>
				{/if}
			</div>
		{/if}

		<Dialog.Footer>
			<Button variant="outline" onclick={onClose}>Chiudi</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
