<script lang="ts">
	// I tre stati non pieni di una regione che carica dati: in corso, vuota, errore. Prima
	// esistevano copiati parola per parola in vault/personale e vault/aziendale (blocchi
	// identici byte per byte) più lo stesso spinner in altri cinque punti — una modifica alla
	// voce di uno stato ne lasciava indietro sei.
	import type { Snippet } from 'svelte';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import Mascot from '#lib/components/mascot.svelte';
	import { cn } from '#lib/utils.ts';

	interface Props {
		kind: 'loading' | 'empty' | 'error';
		/** Titolo dello stato. Per `loading` di solito basta il testo di servizio. */
		title?: string;
		description?: string;
		/** L'unica azione che riempie il vuoto, o che riprova dopo un errore. */
		action?: Snippet;
		class?: string;
	}

	let { kind, title, description, action, class: className }: Props = $props();
</script>

{#if kind === 'loading'}
	<div
		class={cn('text-muted-foreground flex items-center gap-2 py-6 text-sm', className)}
		role="status"
	>
		<LoaderCircleIcon class="size-4 animate-spin" />
		{title ?? 'Caricamento in corso…'}
	</div>
{:else}
	<div class={cn('flex flex-col items-center gap-4 py-10 text-center', className)}>
		<Mascot variant="bust" mood={kind === 'error' ? 'sad' : 'scan'} class="h-16 w-auto" />
		{#if title}
			<h3 class="text-foreground">{title}</h3>
		{/if}
		{#if description}
			<p class="text-muted-foreground max-w-sm text-sm">{description}</p>
		{/if}
		{#if action}
			{@render action()}
		{/if}
	</div>
{/if}
