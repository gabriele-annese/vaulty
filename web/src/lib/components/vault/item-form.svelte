<script lang="ts">
	// Form di creazione/modifica di un elemento del vault: testo libero o file, stesso
	// schema applicativo di D17 (.plan/DECISIONS.md) — {t:'text',title,d} o
	// {t:'file',title,n,m,d}. Componente "muto" rispetto alla cifratura e al trasporto di
	// rete: produce solo un VaultItemContent in chiaro e lo passa a onSubmit — cifrare
	// (scegliendo l'ItemContext giusto) e salvare è compito del chiamante. Così lo stesso
	// form è riutilizzabile sia per creazione che per modifica, e potenzialmente anche dal
	// vault aziendale (Task D): nessun riferimento qui a "personale" o a un vaultId.
	//
	// Esposto da #lib/components/vault/: il Task D può importarlo così com'è se gli serve
	// lo stesso form, senza esserne obbligato.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Textarea } from '#lib/components/ui/textarea/index.ts';
	import * as Tabs from '#lib/components/ui/tabs/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import { b64urlEncode } from '#lib/crypto/crypto.ts';
	import type { VaultItemContent } from '#lib/api/vault-shared.ts';

	// Stessi limiti per elemento di FORMAT.md/VAULT_FORMAT.md (64 KiB testo, 10 MiB file):
	// niente di diverso per il vault.
	const MAX_TEXT_BYTES = 64 * 1024;
	const MAX_FILE_BYTES = 10 * 1024 * 1024;

	interface Props {
		open: boolean;
		mode: 'create' | 'edit';
		/** Contenuto da precompilare in modifica; ignorato (si parte vuoti) in creazione. */
		initial?: VaultItemContent;
		busy: boolean;
		errorMessage: string | null;
		onSubmit: (content: VaultItemContent) => void;
		onCancel: () => void;
	}

	let {
		open = $bindable(),
		mode,
		initial,
		busy,
		errorMessage,
		onSubmit,
		onCancel
	}: Props = $props();

	let title = $state('');
	// Stringa invece dell'unione 'text'|'file' solo per compatibilità con il tipo `value`
	// (string) di Tabs.Root — convertita esplicitamente nei punti in cui conta (submit).
	let kind = $state('text');
	let text = $state('');
	let fileName = $state('');
	let fileMime = $state('');
	let fileDataB64 = $state('');
	let localError = $state<string | null>(null);

	// Risincronizza il form ogni volta che si apre: il componente resta montato tra
	// un'apertura e l'altra (è il chiamante a tenerlo nel DOM e a cambiare `open`), quindi
	// senza questo i campi di un elemento precedente resterebbero visibili nel successivo.
	$effect(() => {
		if (!open) return;
		title = initial?.title ?? '';
		kind = initial?.t ?? 'text';
		text = initial?.t === 'text' ? initial.d : '';
		fileName = initial?.t === 'file' ? initial.n : '';
		fileMime = initial?.t === 'file' ? initial.m : '';
		fileDataB64 = initial?.t === 'file' ? initial.d : '';
		localError = null;
	});

	async function onFileChange(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		if (file.size > MAX_FILE_BYTES) {
			localError = 'Il file è troppo grande (massimo 10 MB).';
			input.value = '';
			return;
		}
		const bytes = new Uint8Array(await file.arrayBuffer());
		fileDataB64 = b64urlEncode(bytes);
		fileName = file.name;
		fileMime = file.type || 'application/octet-stream';
		localError = null;
	}

	function submit() {
		localError = null;
		if (title.trim() === '') {
			localError = 'Il titolo è obbligatorio.';
			return;
		}
		if (kind === 'file') {
			if (!fileDataB64) {
				localError = 'Scegli un file.';
				return;
			}
			onSubmit({ t: 'file', title: title.trim(), n: fileName, m: fileMime, d: fileDataB64 });
			return;
		}
		if (new TextEncoder().encode(text).length > MAX_TEXT_BYTES) {
			localError = 'Il testo è troppo lungo (massimo 64 KB).';
			return;
		}
		onSubmit({ t: 'text', title: title.trim(), d: text });
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{mode === 'create' ? 'Nuovo elemento' : 'Modifica elemento'}</Dialog.Title>
			<Dialog.Description>
				Il contenuto viene cifrato in questo browser prima di essere salvato: nessuno
				oltre a te può leggerlo.
			</Dialog.Description>
		</Dialog.Header>

		<div class="flex flex-col gap-4">
			<div class="flex flex-col gap-1.5">
				<Label for="item-title">Titolo</Label>
				<Input id="item-title" bind:value={title} disabled={busy} placeholder="Es. Password Wi-Fi ufficio" />
			</div>

			<Tabs.Root bind:value={kind}>
				<Tabs.List>
					<Tabs.Trigger value="text" disabled={busy}>Testo</Tabs.Trigger>
					<Tabs.Trigger value="file" disabled={busy}>File</Tabs.Trigger>
				</Tabs.List>
				<Tabs.Content value="text">
					<Textarea
						bind:value={text}
						disabled={busy}
						rows={6}
						placeholder="Scrivi qui il contenuto da proteggere"
					/>
				</Tabs.Content>
				<Tabs.Content value="file">
					<input type="file" onchange={onFileChange} disabled={busy} class="text-sm" />
					{#if fileName}
						<p class="text-muted-foreground mt-1.5 text-sm">File selezionato: {fileName}</p>
					{/if}
				</Tabs.Content>
			</Tabs.Root>

			{#if localError || errorMessage}
				<Alert variant="destructive">
					<AlertDescription>{localError ?? errorMessage}</AlertDescription>
				</Alert>
			{/if}
		</div>

		<Dialog.Footer>
			<Button variant="outline" onclick={onCancel} disabled={busy}>Annulla</Button>
			<Button onclick={submit} disabled={busy}>
				{#if busy}
					<LoaderCircleIcon class="animate-spin" />
				{/if}
				Salva
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
