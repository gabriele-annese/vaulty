<script module lang="ts">
	// Tipi esportati in un <script module> separato: un <script> di istanza con l'attributo
	// `generics` non ammette `export` arbitrari (solo i veri export ES vivono nello script
	// di modulo) — qui il parametro T non è disponibile, quindi SegmentedOption resta
	// genericamente vincolato a `string | number` e viene istanziato con il T concreto al
	// punto d'uso in Props sotto.
	import type { Component } from 'svelte';

	export interface SegmentedOption<V extends string | number = string> {
		value: V;
		label: string;
		icon?: Component;
	}
</script>

<script lang="ts" generics="T extends string | number">
	// Controllo generico "scegli esattamente 1 di N opzioni", pensato per sostituire pulsanti
	// indipendenti (flex gap-2 di Button scollegati, ciascuno con la propria forma) con un
	// unico elemento visivo coeso — un solo contenitore con un bordo, i segmenti dentro senza
	// spazi tra loro. Non è un wrapper di un componente shadcn-svelte (vive in
	// #lib/components/, non sotto ui/): bits-ui non ha un primitivo "toggle group" già
	// installato in questo progetto, e introdurne uno (o un Popover/Select con overlay
	// posizionato) solo per questo sarebbe una superficie CSP nuova ed evitabile (la CSP
	// reale del frontend è `style-src 'self'`, senza 'unsafe-inline': nessun componente
	// installato oggi usa un overlay Floating-UI, e questo controllo non ne ha bisogno).
	// T può essere string O number (es. i preset di scadenza di condividi/+page.svelte sono
	// numeri di secondi) — mai altro, per poter confrontare i valori con === in sicurezza.
	//
	// role="group" + aria-pressed per ogni segmento (non role="tablist"/"tab"): è la
	// semantica giusta per "un'impostazione con N valori possibili", diversa da una vera
	// navigazione a tab — stessa interpretazione già usata dai pulsanti di preset scadenza
	// in condividi/+page.svelte prima di questo refactor.
	import { cn } from '#lib/utils.ts';

	interface Props {
		options: SegmentedOption<T>[];
		value: T;
		disabled?: boolean;
		ariaLabel: string;
		class?: string;
		/** Chiamata DOPO l'aggiornamento di `value`, con il nuovo valore — additiva, opzionale. */
		onchange?: (value: T) => void;
	}

	let {
		options,
		value = $bindable(),
		disabled = false,
		ariaLabel,
		class: className,
		onchange
	}: Props = $props();
</script>

<!-- Traccia in paper nudo con una cornice hairline, non un riquadro riempito: in Vantage la
     profondità viene dalla chiarezza del fondo, e il segmento attivo deve leggersi come
     ACCESO. Prima era l'opposto: traccia su paper-2 e segmento attivo su paper, cioè più
     scuro dello sfondo su cui poggiava, e sembrava un buco invece di una selezione. -->
<div
	role="group"
	aria-label={ariaLabel}
	class={cn(
		'inline-flex gap-0.5 rounded-pill border border-[var(--color-rule)] bg-transparent p-0.5',
		className
	)}
>
	{#each options as option (option.value)}
		{@const active = option.value === value}
		<button
			type="button"
			aria-pressed={active}
			{disabled}
			class={cn(
				// py-2.5 sotto `sm:` (stesso spartiacque di button.svelte/input.svelte): un
				// segmento comodo da toccare col dito su schermo stretto.
				'inline-flex flex-1 items-center justify-center gap-1.5 rounded-pill px-4 py-3 text-sm whitespace-nowrap transition-colors sm:py-1.5',
				'disabled:pointer-events-none disabled:opacity-50',
				active
					? 'bg-secondary text-foreground'
					: 'text-muted-foreground hover:text-foreground'
			)}
			onclick={() => {
				value = option.value;
				onchange?.(option.value);
			}}
		>
			{#if option.icon}
				{@const Icon = option.icon}
				<Icon class="size-4" />
			{/if}
			{option.label}
		</button>
	{/each}
</div>
