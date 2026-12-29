<script lang="ts">
	// Unico punto che renderizza sia le righe-lista sia le celle-griglia, per una BrowseEntry
	// (cartella o elemento): lista e griglia sono due resi dello stesso array filtrato da
	// #lib/vault/browse.ts, non due flussi dati separati — qui si decide solo "come appare",
	// mai "cosa c'è".
	//
	// Pulsanti matita/cestino: l'opacità-0-finché-non-hover si applica SOLO da `sm:` in su
	// (desktop/mouse). Sotto `sm:` restano sempre visibili — un `:hover` che su touch non
	// scatta mai renderebbe quei pulsanti irraggiungibili su telefono, non solo esteticamente
	// nascosti (bug reale: verificato che su schermo stretto, in vista griglia, non c'era
	// alcun modo di modificare o eliminare un elemento).
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Badge } from '#lib/components/ui/badge/index.ts';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import FileIcon from '@lucide/svelte/icons/file';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import KeyRoundIcon from '@lucide/svelte/icons/key-round';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import TrashIcon from '@lucide/svelte/icons/trash';
	import Share2Icon from '@lucide/svelte/icons/share-2';
	import type { Component } from 'svelte';
	import type { BrowseEntry, ListEntry } from '#lib/vault/browse.ts';
	import type { FolderNode } from '#lib/api/vault-shared.ts';

	// Un'icona per ciascun tipo di elemento: credenziale (chiave), file, testo semplice —
	// riusata identica in lista e griglia, così le due viste non possono andare fuori
	// sincrono tra loro su "come appare" un dato tipo.
	function iconFor(type: ListEntry['type']): Component {
		if (type === 'credential') return KeyRoundIcon;
		if (type === 'file') return FileIcon;
		return FileTextIcon;
	}

	// Data dell'ultima modifica, in cifre tabulari e in formato italiano. Il dato esiste
	// nell'API da sempre (VaultItem.updatedAt) e non è mai stato mostrato: in un registro di
	// elementi cifrati "quando l'ho toccato l'ultima volta" è spesso l'unico appiglio per
	// riconoscere la voce giusta fra dieci password dello stesso servizio.
	const formatoData = new Intl.DateTimeFormat('it-IT', {
		day: '2-digit',
		month: '2-digit',
		year: 'numeric'
	});

	function dataBreve(iso: string): string {
		const d = new Date(iso);
		return Number.isNaN(d.getTime()) ? '' : formatoData.format(d);
	}

	interface Props {
		mode: 'list' | 'grid';
		entry: BrowseEntry;
		onOpenItem: (entry: ListEntry) => void;
		onNavigateFolder: (id: string) => void;
		onEditItem: (entry: ListEntry) => void;
		onDeleteItem: (entry: ListEntry) => void;
		onRenameFolder: (node: FolderNode) => void;
		onDeleteFolder: (node: FolderNode) => void;
		/**
		 * Mostra/nasconde rispettivamente matita e cestino, su elementi E cartelle (una
		 * cartella è, sotto il cofano, lo stesso "registro" nascosto — stesso gate).
		 * Default `true`: `vault/personale/+page.svelte` non passa queste prop e deve
		 * continuare a mostrare sempre entrambi i pulsanti, esattamente come oggi.
		 */
		canEdit?: boolean;
		canDelete?: boolean;
		/**
		 * Condivisione con link temporaneo (D41). Opzionale come canEdit/canDelete: una pagina
		 * che non passa onShareItem non mostra il pulsante. Vale solo sugli ELEMENTI, mai sulle
		 * cartelle: una cartella non ha un contenuto proprio da cifrare in un link.
		 */
		onShareItem?: (entry: ListEntry) => void;
		/**
		 * Selezione multipla (D41). Quando `selectable` è vero ogni elemento mostra una casella;
		 * le cartelle non ne hanno mai una (si naviga dentro, non si selezionano). Un elemento
		 * `broken` non è selezionabile: non si potrebbe comunque decifrarlo per condividerlo.
		 */
		selectable?: boolean;
		selected?: boolean;
		onToggleSelect?: (entry: ListEntry) => void;
	}

	let {
		mode,
		entry,
		onOpenItem,
		onNavigateFolder,
		onEditItem,
		onDeleteItem,
		onRenameFolder,
		onDeleteFolder,
		canEdit = true,
		canDelete = true,
		onShareItem,
		selectable = false,
		selected = false,
		onToggleSelect
	}: Props = $props();

	// Casella nativa stilizzata con classi: `accent-color` da CSS, mai un attributo style=
	// (la CSP è style-src 'self', vedi docs/DESIGN.md).
	const CHECKBOX_CLASS =
		'size-4 shrink-0 cursor-pointer accent-[var(--color-signal)] disabled:cursor-not-allowed disabled:opacity-40';
</script>

<!-- La riga di un REGISTRO, non di un elenco: le colonne sono allineate fra una riga e
     l'altra (griglia, non flex), così titolo, tag e data si leggono incolonnati scorrendo
     con l'occhio. La data dell'ultima modifica è in cifre tabulari — è la "voce misurata"
     del tema, ed è anche il motivo per cui le colonne restano dritte. -->
{#if mode === 'list'}
	<li
		class="group border-border grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 border-b py-3 last:border-b-0 sm:grid-cols-[auto_minmax(0,1fr)_auto_auto]"
	>
		{#if entry.kind === 'folder'}
			<FolderIcon class="text-muted-foreground size-4 shrink-0" />
			<button
				type="button"
				class="min-w-0 flex-1 truncate text-left text-sm hover:underline"
				onclick={() => onNavigateFolder(entry.node.id)}
			>
				{entry.node.name}
				<span class="text-muted-foreground">({entry.itemCount})</span>
			</button>
			<span class="num text-muted-foreground hidden text-sm sm:inline">
				{entry.itemCount}<span class="u">&thinsp;{entry.itemCount === 1 ? 'voce' : 'voci'}</span>
			</span>
			{#if canEdit || canDelete}
				<div class="flex shrink-0 gap-1 sm:opacity-0 sm:transition-opacity sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
					{#if canEdit}
						<Button variant="ghost" size="icon-sm" onclick={() => onRenameFolder(entry.node)}>
							<PencilIcon />
							<span class="sr-only">Rinomina</span>
						</Button>
					{/if}
					{#if canDelete}
						<Button variant="ghost" size="icon-sm" onclick={() => onDeleteFolder(entry.node)}>
							<TrashIcon />
							<span class="sr-only">Elimina</span>
						</Button>
					{/if}
				</div>
			{:else}
				<span></span>
			{/if}
		{:else}
			{@const Icon = iconFor(entry.entry.type)}
			<span class="flex shrink-0 items-center gap-2">
				{#if selectable}
					<input
						type="checkbox"
						class={CHECKBOX_CLASS}
						checked={selected}
						disabled={entry.entry.broken}
						aria-label="Seleziona {entry.entry.title}"
						onchange={() => onToggleSelect?.(entry.entry)}
					/>
				{/if}
				<Icon class="text-muted-foreground size-4" />
			</span>
			<button
				type="button"
				class="min-w-0 flex-1 text-left text-sm disabled:cursor-default"
				disabled={entry.entry.broken}
				onclick={() => onOpenItem(entry.entry)}
			>
				<span class="truncate hover:underline" class:no-underline={entry.entry.broken}>{entry.entry.title}</span>
				{#if entry.pathLabel}
					<span class="text-muted-foreground block text-xs">{entry.pathLabel}</span>
				{/if}
				{#if entry.entry.tags.length > 0}
					<span class="mt-1 flex flex-wrap gap-1">
						{#each entry.entry.tags as tag (tag)}
							<Badge variant="outline">{tag}</Badge>
						{/each}
					</span>
				{/if}
			</button>
			<span class="num text-muted-foreground hidden text-sm whitespace-nowrap sm:inline">
				{dataBreve(entry.entry.item.updatedAt)}
			</span>
			{#if canEdit || canDelete || onShareItem}
				<div class="flex shrink-0 gap-1">
					{#if onShareItem}
						<Button
							variant="ghost"
							size="icon-sm"
							disabled={entry.entry.broken}
							onclick={() => onShareItem?.(entry.entry)}
						>
							<Share2Icon />
							<span class="sr-only">Condividi</span>
						</Button>
					{/if}
					{#if canEdit}
						<Button variant="ghost" size="icon-sm" disabled={entry.entry.broken} onclick={() => onEditItem(entry.entry)}>
							<PencilIcon />
							<span class="sr-only">Modifica</span>
						</Button>
					{/if}
					{#if canDelete}
						<Button variant="ghost" size="icon-sm" onclick={() => onDeleteItem(entry.entry)}>
							<TrashIcon />
							<span class="sr-only">Elimina</span>
						</Button>
					{/if}
				</div>
			{:else}
				<span></span>
			{/if}
		{/if}
	</li>
{:else if entry.kind === 'folder'}
	<div class="ticks group relative flex flex-col items-center gap-2 rounded-card p-4 text-center">
		<!--
			Riga azioni PRIMA del pulsante principale, non più sovrapposta ad esso: su schermo
			stretto (card di griglia strette, 2 colonne) un overlay sempre visibile a 36px
			finiva per coprire l'icona centrale della card — bug reale, verificato con uno
			screenshot a 360px. w-full/justify-end la mette in cima come riga propria (spinge
			giù il resto col gap del flex-col); da `sm:` in su torna un overlay in angolo,
			visibile solo in hover, esattamente come prima (le card desktop, a 3 colonne, hanno
			margine a sufficienza).
		-->
		{#if canEdit || canDelete}
			<div class="flex w-full justify-end gap-1 sm:absolute sm:right-1.5 sm:top-1.5 sm:w-auto sm:opacity-0 sm:transition-opacity sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
				{#if canEdit}
					<Button variant="ghost" size="icon-xs" onclick={() => onRenameFolder(entry.node)}>
						<PencilIcon />
						<span class="sr-only">Rinomina</span>
					</Button>
				{/if}
				{#if canDelete}
					<Button variant="ghost" size="icon-xs" onclick={() => onDeleteFolder(entry.node)}>
						<TrashIcon />
						<span class="sr-only">Elimina</span>
					</Button>
				{/if}
			</div>
		{/if}
		<button
			type="button"
			class="flex flex-col items-center gap-2"
			onclick={() => onNavigateFolder(entry.node.id)}
		>
			<FolderIcon class="text-muted-foreground size-10" />
			<span class="w-full truncate text-sm">{entry.node.name}</span>
			<span class="num text-muted-foreground text-xs">
				{entry.itemCount}<span class="u">&thinsp;{entry.itemCount === 1 ? 'elemento' : 'elementi'}</span>
			</span>
		</button>
	</div>
{:else}
	{@const Icon = iconFor(entry.entry.type)}
	<div class="ticks group relative flex flex-col items-center gap-2 rounded-card p-4 text-center">
		{#if selectable}
			<!-- In alto a SINISTRA, dove non collide con la riga di azioni (che su schermo
			     stretto occupa tutta la larghezza in cima alla card). -->
			<input
				type="checkbox"
				class="{CHECKBOX_CLASS} absolute left-2 top-2"
				checked={selected}
				disabled={entry.entry.broken}
				aria-label="Seleziona {entry.entry.title}"
				onchange={() => onToggleSelect?.(entry.entry)}
			/>
		{/if}
		{#if canEdit || canDelete || onShareItem}
			<div class="flex w-full justify-end gap-1 sm:absolute sm:right-1.5 sm:top-1.5 sm:w-auto sm:opacity-0 sm:transition-opacity sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
				{#if onShareItem}
					<Button
						variant="ghost"
						size="icon-xs"
						disabled={entry.entry.broken}
						onclick={() => onShareItem?.(entry.entry)}
					>
						<Share2Icon />
						<span class="sr-only">Condividi</span>
					</Button>
				{/if}
				{#if canEdit}
					<Button variant="ghost" size="icon-xs" disabled={entry.entry.broken} onclick={() => onEditItem(entry.entry)}>
						<PencilIcon />
						<span class="sr-only">Modifica</span>
					</Button>
				{/if}
				{#if canDelete}
					<Button variant="ghost" size="icon-xs" onclick={() => onDeleteItem(entry.entry)}>
						<TrashIcon />
						<span class="sr-only">Elimina</span>
					</Button>
				{/if}
			</div>
		{/if}
		<button
			type="button"
			class="flex flex-col items-center gap-2 disabled:cursor-default"
			disabled={entry.entry.broken}
			onclick={() => onOpenItem(entry.entry)}
		>
			<Icon class="text-muted-foreground size-10" />
			<span class="w-full truncate text-sm">{entry.entry.title}</span>
			{#if entry.entry.tags.length > 0}
				<span class="flex flex-wrap justify-center gap-1">
					{#each entry.entry.tags.slice(0, 2) as tag (tag)}
						<Badge variant="outline">{tag}</Badge>
					{/each}
				</span>
			{/if}
		</button>
	</div>
{/if}
