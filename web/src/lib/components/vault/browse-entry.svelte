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
		canDelete = true
	}: Props = $props();
</script>

{#if mode === 'list'}
	<li class="group flex items-center gap-3 py-3">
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
			{/if}
		{:else}
			{@const Icon = iconFor(entry.entry.type)}
			<Icon class="text-muted-foreground size-4 shrink-0" />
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
					<span class="mt-0.5 flex flex-wrap gap-1">
						{#each entry.entry.tags as tag (tag)}
							<Badge variant="secondary">{tag}</Badge>
						{/each}
					</span>
				{/if}
			</button>
			{#if canEdit || canDelete}
				<div class="flex shrink-0 gap-1">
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
			{/if}
		{/if}
	</li>
{:else if entry.kind === 'folder'}
	<div class="group relative flex flex-col items-center gap-2 rounded-md border p-4 text-center">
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
			<span class="text-muted-foreground text-xs">{entry.itemCount} elementi</span>
		</button>
	</div>
{:else}
	{@const Icon = iconFor(entry.entry.type)}
	<div class="group relative flex flex-col items-center gap-2 rounded-md border p-4 text-center">
		{#if canEdit || canDelete}
			<div class="flex w-full justify-end gap-1 sm:absolute sm:right-1.5 sm:top-1.5 sm:w-auto sm:opacity-0 sm:transition-opacity sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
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
						<Badge variant="secondary">{tag}</Badge>
					{/each}
				</span>
			{/if}
		</button>
	</div>
{/if}
