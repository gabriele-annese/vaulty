<script lang="ts">
	// Crea una cartella o rinomina+sposta quella esistente. A differenza di ConfirmDialog
	// (nessun campo) questo dialogo ha bisogno di un vero input, quindi non è un riuso di
	// quel componente. Il selettore della cartella superiore è un <select> nativo stilizzato
	// (mai un Popover/Select di bits-ui): stessa scelta, per lo stesso motivo di CSP, già
	// spiegata in #lib/components/segmented-control.svelte.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';

	export interface ParentOption {
		id: string | null;
		label: string;
	}

	interface Props {
		open: boolean;
		mode: 'create' | 'rename';
		initialName?: string;
		initialParentId?: string | null;
		/** Già filtrate dal chiamante (in rename: esclude la cartella stessa e i suoi discendenti). */
		parentOptions: ParentOption[];
		busy: boolean;
		errorMessage: string | null;
		onSubmit: (name: string, parentId: string | null) => void;
		onCancel: () => void;
	}

	let {
		open = $bindable(),
		mode,
		initialName,
		initialParentId,
		parentOptions,
		busy,
		errorMessage,
		onSubmit,
		onCancel
	}: Props = $props();

	let name = $state('');
	let parentId = $state<string | null>(null);
	let localError = $state<string | null>(null);

	// Stesso pattern di ItemForm: il componente resta montato tra un'apertura e l'altra,
	// quindi risincronizziamo i campi ogni volta che `open` diventa true.
	$effect(() => {
		if (!open) return;
		name = initialName ?? '';
		parentId = initialParentId ?? null;
		localError = null;
	});

	function submit() {
		localError = null;
		if (name.trim() === '') {
			localError = 'Il nome della cartella è obbligatorio.';
			return;
		}
		onSubmit(name.trim(), parentId);
	}

	// <select> con value={string|null}: il valore "radice" (null) è codificato come la
	// stringa vuota nell'elemento HTML <option>, mai confuso con un vero id (gli id delle
	// cartelle sono UUID, non possono mai essere la stringa vuota).
	function onParentChange(e: Event) {
		const v = (e.currentTarget as HTMLSelectElement).value;
		parentId = v === '' ? null : v;
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{mode === 'create' ? 'Nuova cartella' : 'Rinomina cartella'}</Dialog.Title>
		</Dialog.Header>

		<div class="flex flex-col gap-4">
			<div class="flex flex-col gap-1.5">
				<Label for="folder-name">Nome</Label>
				<Input id="folder-name" bind:value={name} disabled={busy} placeholder="Es. Lavoro" />
			</div>

			<div class="flex flex-col gap-1.5">
				<Label for="folder-parent">Posizione</Label>
				<div class="relative">
					<select
						id="folder-parent"
						value={parentId ?? ''}
						onchange={onParentChange}
						disabled={busy}
						class="border-input focus-visible:ring-ring/50 h-11 sm:h-9 w-full appearance-none rounded-md border bg-background px-3 pr-8 text-sm outline-none focus-visible:ring-3 disabled:opacity-50"
					>
						{#each parentOptions as option (option.id ?? 'root')}
							<option value={option.id ?? ''}>{option.label}</option>
						{/each}
					</select>
					<ChevronDownIcon class="text-muted-foreground pointer-events-none absolute right-2.5 top-1/2 size-4 -translate-y-1/2" />
				</div>
			</div>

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
