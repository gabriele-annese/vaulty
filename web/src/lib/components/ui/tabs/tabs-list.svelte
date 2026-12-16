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
-->
<TabsPrimitive.List
	bind:ref
	data-slot="tabs-list"
	class={cn(
		"group/tabs-list inline-flex w-full items-center gap-6 border-b border-border text-muted-foreground",
		className
	)}
	{...restProps}
/>
