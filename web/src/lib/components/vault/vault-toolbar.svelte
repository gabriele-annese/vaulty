<script lang="ts">
	// Barra sopra l'elenco di un vault: ricerca, navigazione a briciole di pane (sostituita
	// da "Risultati per «query»" durante la ricerca), cambio vista lista/griglia, nuova
	// cartella, import/export CSV, e — solo se esistono tag noti — i chip di filtro. Componente di sola
	// presentazione: tutta la logica di filtro vive in #lib/vault/browse.ts, qui si prende
	// solo in input lo stato già calcolato dalla pagina chiamante.
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { badgeVariants } from '#lib/components/ui/badge/index.ts';
	import SegmentedControl, { type SegmentedOption } from '#lib/components/segmented-control.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import SearchIcon from '@lucide/svelte/icons/search';
	import XIcon from '@lucide/svelte/icons/x';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import FolderPlusIcon from '@lucide/svelte/icons/folder-plus';
	import UploadIcon from '@lucide/svelte/icons/upload';
	import CheckSquareIcon from '@lucide/svelte/icons/square-check-big';
	import DownloadIcon from '@lucide/svelte/icons/download';
	import ListIcon from '@lucide/svelte/icons/list';
	import LayoutGridIcon from '@lucide/svelte/icons/layout-grid';
	import type { FolderNode } from '#lib/api/vault-shared.ts';
	import type { VaultViewMode } from '#lib/state/vault-view-prefs.svelte.ts';

	interface Props {
		search: string;
		viewMode: VaultViewMode;
		allTags: string[];
		/**
		 * Mutato DIRETTAMENTE qui (.add/.delete), non riassegnato — per questo deve essere
		 * un'istanza di `SvelteSet` (da "svelte/reactivity"), non un `Set` nativo dentro
		 * `$state(new Set())`: un Proxy di $state attorno a un Set nativo non rende
		 * reattive le chiamate ai suoi metodi (limite noto di Svelte 5 sui tipi
		 * built-in — SvelteSet esiste proprio per questo).
		 */
		selectedTags: Set<string>;
		/** Dalla radice alla cartella corrente (esclusa la radice stessa, che non ha un FolderNode). */
		breadcrumb: FolderNode[];
		onNavigate: (folderId: string | null) => void;
		onNewFolder: () => void;
		/**
		 * Mostra/nasconde "Nuova cartella". Default `true` (stesso principio delle prop
		 * `canEdit`/`canDelete` di browse-entry.svelte): chi non passa questa prop continua
		 * a vedere il pulsante esattamente come oggi.
		 */
		canCreateFolder?: boolean;
		/**
		 * Quante voci la ricerca sta mostrando. Serve solo durante una ricerca: è l'unico
		 * punto dell'interfaccia dove il lime significa letteralmente ciò che significa nel
		 * tema — "trovato". Opzionale: chi non la passa vede la barra come prima.
		 */
		resultCount?: number;
		/**
		 * Import/export CSV (D40). Opzionali come `canCreateFolder`: una pagina che non li
		 * passa non mostra i pulsanti — è così che il vault aziendale nasconde "Importa" a un
		 * Lettore senza che questo componente debba sapere cosa sia un ruolo.
		 */
		onImportCsv?: () => void;
		onExportCsv?: () => void;
		/**
		 * Modalità selezione (D41). Le caselle non sono sempre visibili: su ogni riga sarebbero
		 * rumore permanente per una funzione che si usa di rado, e un hover non scatta mai su
		 * touch — quindi la si accende esplicitamente da qui.
		 */
		onToggleSelection?: () => void;
		selectionMode?: boolean;
	}

	let {
		search = $bindable(),
		viewMode = $bindable(),
		allTags,
		selectedTags,
		breadcrumb,
		onNavigate,
		resultCount,
		onNewFolder,
		onImportCsv,
		onExportCsv,
		onToggleSelection,
		selectionMode = false,
		canCreateFolder = true
	}: Props = $props();

	const searching = $derived(search.trim() !== '');

	const viewOptions: SegmentedOption<VaultViewMode>[] = [
		{ value: 'list', label: 'Lista', icon: ListIcon },
		{ value: 'grid', label: 'Griglia', icon: LayoutGridIcon }
	];

	function toggleTag(tag: string) {
		if (selectedTags.has(tag)) selectedTags.delete(tag);
		else selectedTags.add(tag);
	}
</script>

<div class="flex flex-col gap-3">
	<div class="relative">
		<SearchIcon class="text-muted-foreground pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2" />
		<Input bind:value={search} placeholder="Cerca per titolo, tag o cartella…" class="pl-8 pr-10" />
		{#if search !== ''}
			<button
				type="button"
				aria-label="Pulisci la ricerca"
				class="text-muted-foreground hover:text-foreground absolute right-1 top-1/2 flex size-9 -translate-y-1/2 items-center justify-center sm:size-7"
				onclick={() => (search = '')}
			>
				<XIcon class="size-4" />
			</button>
		{/if}
	</div>

	<div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-2">
		{#if searching}
			<!-- "Trovato" è esattamente ciò che il lime significa nel tema, e questo è il solo
			     punto dell'app in cui la parola è letterale. Il conteggio è in cifre tabulari:
			     cambiando i caratteri della ricerca il numero non fa saltare la riga. -->
			<p class="text-muted-foreground flex min-w-0 items-center gap-2 text-sm">
				<LiveDot on={(resultCount ?? 0) > 0} label="Esito della ricerca:" />
				<span class="min-w-0 truncate">Risultati per «{search.trim()}»</span>
				{#if resultCount !== undefined}
					<span class="num text-foreground shrink-0">
						{resultCount}<span class="u">&thinsp;{resultCount === 1 ? 'trovato' : 'trovati'}</span>
					</span>
				{/if}
			</p>
		{:else}
			<nav aria-label="Percorso cartelle" class="flex min-w-0 items-center gap-1 overflow-x-auto text-sm">
				<button
					type="button"
					class="text-muted-foreground hover:text-foreground shrink-0 hover:underline"
					onclick={() => onNavigate(null)}
				>
					Tutti
				</button>
				{#each breadcrumb as node, i (node.id)}
					<ChevronRightIcon class="text-muted-foreground size-3.5 shrink-0" />
					{#if i === breadcrumb.length - 1}
						<span class="text-foreground shrink-0">{node.name}</span>
					{:else}
						<button
							type="button"
							class="text-muted-foreground hover:text-foreground shrink-0 hover:underline"
							onclick={() => onNavigate(node.id)}
						>
							{node.name}
						</button>
					{/if}
				{/each}
			</nav>
		{/if}

		<!--
			flex-wrap (non più shrink-0): a schermi stretti "Nuova cartella" + il controllo
			vista insieme sono più larghi della riga disponibile — bug reale verificato in un
			browser vero, causava scroll ORIZZONTALE DELL'INTERA PAGINA (non solo di questo
			gruppo), perché shrink-0 impediva anche solo di andare a capo. flex-wrap lascia che
			i due finiscano su righe separate quando non c'è posto per entrambi sulla stessa.
		-->
		<div class="flex w-full flex-wrap items-center justify-end gap-2 sm:w-auto">
			{#if canCreateFolder}
				<Button
					type="button"
					variant="ghost"
					size="sm"
					disabled={searching}
					onclick={onNewFolder}
				>
					<FolderPlusIcon />
					Nuova cartella
				</Button>
			{/if}
			{#if onToggleSelection}
				<Button
					type="button"
					variant={selectionMode ? 'secondary' : 'ghost'}
					size="sm"
					aria-pressed={selectionMode}
					onclick={onToggleSelection}
				>
					<CheckSquareIcon />
					Seleziona
				</Button>
			{/if}
			{#if onImportCsv}
				<Button type="button" variant="ghost" size="sm" disabled={searching} onclick={onImportCsv}>
					<UploadIcon />
					Importa CSV
				</Button>
			{/if}
			{#if onExportCsv}
				<Button type="button" variant="ghost" size="sm" disabled={searching} onclick={onExportCsv}>
					<DownloadIcon />
					Esporta CSV
				</Button>
			{/if}
			<SegmentedControl options={viewOptions} bind:value={viewMode} ariaLabel="Modalità di visualizzazione" />
		</div>
	</div>

	{#if allTags.length > 0}
		<div class="flex flex-wrap gap-1.5">
			{#each allTags as tag (tag)}
				{@const active = selectedTags.has(tag)}
				<button
					type="button"
					aria-pressed={active}
					class={badgeVariants({ variant: active ? 'default' : 'outline' })}
					onclick={() => toggleTag(tag)}
				>
					{tag}
				</button>
			{/each}
		</div>
	{/if}
</div>
