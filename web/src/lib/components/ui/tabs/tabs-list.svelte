<script lang="ts">
	import { Tabs as TabsPrimitive } from "bits-ui";
	import { cn } from "#lib/utils.js";

	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: TabsPrimitive.ListProps = $props();
</script>

<!--
	Una sola riga sottile (border-b), non più il contenitore a pillola di prima: quello
	imponeva larghezza uguale a ogni etichetta (vedi tabs-trigger.svelte), un disegno adatto a
	poche etichette brevi e simili, non a "Elementi / Membri / Rinnovo della chiave" — tre
	lunghezze molto diverse. Qui ogni trigger occupa solo lo spazio del proprio testo.

	overflow-x-auto: a 360px le tre etichette insieme ("Rinnovo della chiave" da sola è già
	lunga) non ci stanno su una riga — senza questo, l'eccesso non andrebbe a capo (è una
	tablist, non può: ogni trigger deve restare su un'unica riga) e spingerebbe fuori
	l'INTERA PAGINA in scroll orizzontale, come già successo altrove (vedi vault-toolbar.svelte).
	Uno scroll contenuto qui dentro, con la barra nascosta, è il male minore.
-->
<TabsPrimitive.List
	bind:ref
	data-slot="tabs-list"
	class={cn(
		"group/tabs-list inline-flex w-full items-center gap-6 overflow-x-auto border-b border-border text-muted-foreground [scrollbar-width:none] [&::-webkit-scrollbar]:hidden",
		className
	)}
	{...restProps}
/>
