<script lang="ts">
	import { Tabs as TabsPrimitive } from "bits-ui";
	import { cn } from "#lib/utils.js";

	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: TabsPrimitive.TriggerProps = $props();
</script>

<!--
	Bug corretto qui: bits-ui segnala la tab selezionata con l'attributo data-state="active"
	(verificato in node_modules/bits-ui/dist/bits/tabs/tabs.svelte.js, getTabDataState), MAI
	con un attributo data-active a sé — la versione precedente di questo file usava ovunque
	"data-active:...", una classe Tailwind che cerca esattamente quell'attributo inesistente.
	Risultato: nessuna delle regole pensate per evidenziare la tab attiva si applicava mai, le
	tab restavano visivamente indistinguibili tra loro (stesso bug, stessa causa, già trovato e
	corretto in #lib/components/ui/switch/switch.svelte in precedenza in questo progetto). Qui
	sotto si usa sempre "data-[state=active]:...".
-->
<TabsPrimitive.Trigger
	bind:ref
	data-slot="tabs-trigger"
	class={cn(
		"relative inline-flex items-center gap-1.5 pb-3 text-sm font-medium whitespace-nowrap text-foreground/60 transition-colors outline-none",
		"hover:text-foreground",
		"data-[state=active]:text-foreground",
		"focus-visible:rounded-sm focus-visible:ring-2 focus-visible:ring-ring/50",
		"disabled:pointer-events-none disabled:opacity-50",
		"[&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
		// Il trattino sotto l'etichetta: presente sempre (per non spostare il layout al
		// cambio di stato), ma scala da larghezza zero finché la tab non è quella attiva —
		// l'unico movimento deliberato di questo redesign, risponde al click dell'utente
		// (rispetta prefers-reduced-motion già azzerato globalmente in app.css).
		"after:absolute after:inset-x-0 after:-bottom-px after:h-0.5 after:origin-left after:scale-x-0 after:bg-primary after:transition-transform",
		"data-[state=active]:after:scale-x-100",
		className
	)}
	{...restProps}
/>
