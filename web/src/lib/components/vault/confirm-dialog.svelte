<script lang="ts">
	// Dialog di conferma generico per azioni distruttive (qui: eliminare un elemento del
	// vault) — mai un confirm() nativo del browser, che blocca l'interazione in un modo
	// poco coerente con un'app moderna. Non è specifico del vault (nessun riferimento a
	// VaultItem o a un vault in particolare): riutilizzabile per qualunque conferma, anche
	// dal vault aziendale (Task D) o altrove in futuro. Esposto da #lib/components/vault/
	// solo per comodità di posizione, non perché sia legato al vault concettualmente.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';

	interface Props {
		open: boolean;
		title: string;
		description: string;
		confirmLabel?: string;
		busy?: boolean;
		/** Mostrato dentro il dialogo (es. "operazione fallita, riprova") se l'ultimo tentativo è fallito. */
		errorMessage?: string | null;
		onConfirm: () => void;
		onCancel: () => void;
	}

	let {
		open = $bindable(),
		title,
		description,
		confirmLabel = 'Elimina',
		busy = false,
		errorMessage = null,
		onConfirm,
		onCancel
	}: Props = $props();
</script>

<Dialog.Root bind:open>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{title}</Dialog.Title>
			<Dialog.Description>{description}</Dialog.Description>
		</Dialog.Header>
		{#if errorMessage}
			<Alert variant="destructive"><AlertDescription>{errorMessage}</AlertDescription></Alert>
		{/if}
		<Dialog.Footer>
			<Button variant="outline" onclick={onCancel} disabled={busy}>Annulla</Button>
			<Button variant="destructive" onclick={onConfirm} disabled={busy}>
				{#if busy}
					<LoaderCircleIcon class="animate-spin" />
				{/if}
				{confirmLabel}
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
