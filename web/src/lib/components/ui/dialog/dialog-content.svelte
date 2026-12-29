<script lang="ts">
	import { Dialog as DialogPrimitive } from "bits-ui";
	import XIcon from '@lucide/svelte/icons/x';
	import { Button } from "#lib/components/ui/button/index.js";
	import { cn, type WithoutChildrenOrChild } from "#lib/utils.js";
	import DialogOverlay from "./dialog-overlay.svelte";
	import DialogPortal from "./dialog-portal.svelte";
	import type { Snippet } from "svelte";
	import type { ComponentProps } from "svelte";

	let {
		ref = $bindable(null),
		class: className,
		portalProps,
		children,
		showCloseButton = true,
		...restProps
	}: WithoutChildrenOrChild<DialogPrimitive.ContentProps> & {
		portalProps?: WithoutChildrenOrChild<ComponentProps<typeof DialogPortal>>;
		children: Snippet;
		showCloseButton?: boolean;
	} = $props();
</script>

<DialogPortal {...portalProps}>
	<DialogOverlay />
	<!--
		max-h-[calc(100dvh-2rem)] + overflow-y-auto: senza questo, un form alto (es. ItemForm
		con credenziale + cartella + tag) finisce semplicemente fuori schermo su un telefono
		con tastiera aperta (viewport effettivo ridotto) — nessun modo di scorrere fino al
		pulsante "Salva". dvh invece di vh: segue l'altezza reale della viewport mobile (barra
		degli indirizzi inclusa o no), non quella "grande" statica che vh assume sempre.

		grid-cols-[minmax(0,1fr)]: senza questo la colonna implicita di `grid` è `auto`, e la
		base size di una traccia `auto` è la min-content contribution del suo item — che per un
		testo con `white-space: nowrap` (cioè qualunque campo con `truncate`) è la larghezza
		INTERA della stringa. Misurato con l'URL lungo di una credenziale: clientWidth 448px
		contro scrollWidth 1071px. Attenzione: `truncate` azzera il minimo automatico di shrink
		di un item FLEX, non la min-content contribution di una traccia GRID — per questo i campi
		sembrano protetti e non lo sono. E siccome qui c'è anche `overflow-y-auto`, il CSS
		risolve `overflow-x: visible` in `overflow-x: auto`: ne usciva una barra di scorrimento
		orizzontale vera dentro il modale, non un semplice taglio. `overflow-x: hidden` infatti
		NON risolve (provato: taglia il contenuto, la barra resta). La pagina non scorreva perché
		base.css ha `overflow-x: clip` su html/body: è il motivo per cui web/shot.mjs, che
		guarda documentElement.scrollWidth, non l'ha mai visto.
	-->
	<DialogPrimitive.Content
		bind:ref
		data-slot="dialog-content"
		class={cn(
			"bg-popover text-popover-foreground data-open:animate-in data-closed:animate-out data-closed:fade-out-0 data-open:fade-in-0 data-closed:zoom-out-95 data-open:zoom-in-95 ring-foreground/10 grid grid-cols-[minmax(0,1fr)] max-h-[calc(100dvh-2rem)] max-w-[calc(100%_-_2rem)] gap-6 overflow-y-auto rounded-xl p-6 text-sm ring-1 duration-100 sm:max-w-md fixed top-1/2 left-1/2 z-50 w-full -translate-x-1/2 -translate-y-1/2 outline-none",
			className
		)}
		{...restProps}
	>
		{@render children?.()}
		{#if showCloseButton}
			<DialogPrimitive.Close data-slot="dialog-close">
				{#snippet child({ props })}
					<Button variant="ghost" class="absolute top-4 right-4" size="icon-sm" {...props}>
						<XIcon  />
						<span class="sr-only">Close</span>
					</Button>
				{/snippet}
			</DialogPrimitive.Close>
		{/if}
	</DialogPrimitive.Content>
</DialogPortal>
