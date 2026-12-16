<script lang="ts">
	import Mascot from '#lib/components/mascot.svelte';
	import { Button } from '#lib/components/ui/button/index.ts';

	interface Props {
		title?: string;
		description?: string;
	}

	let {
		title = 'In lavorazione.',
		description = 'Questa sezione non è ancora pronta: stiamo ancora scavando.'
	}: Props = $props();
</script>

<div class="flex min-h-[70vh] flex-col items-center justify-center gap-6 text-center">
	<Mascot variant="full" mood="muted" class="h-32 w-auto sm:h-44" />

	<div class="flex flex-col gap-2">
		<h1 class="text-3xl font-bold tracking-tight">{title}</h1>
		<p class="text-muted-foreground max-w-md">{description}</p>
	</div>

	<Button href="/" size="lg">Torna alla home</Button>
</div>
