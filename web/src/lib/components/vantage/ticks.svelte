<script lang="ts">
	// Il contenitore primario di Vantage: una cornice hairline disegnata SOLO ai quattro
	// angoli, come il mirino di uno strumento di misura attorno alla cosa misurata. Sostituisce
	// la Card di shadcn come scatola di default — la Card resta solo dove serve davvero il suo
	// riempimento e la sua gerarchia header/content/footer.
	//
	// La maschera conica vive in app.css (.ticks): qui c'è solo la composizione.
	import type { Snippet } from 'svelte';
	import { cn } from '#lib/utils.ts';

	interface Props {
		/** `quiet` posa il pannello su paper-2 invece che sul fondo nudo. */
		tone?: 'plain' | 'quiet';
		padding?: 'none' | 'sm' | 'md' | 'lg';
		class?: string;
		children: Snippet;
	}

	let { tone = 'plain', padding = 'md', class: className, children }: Props = $props();

	const paddings = {
		none: '',
		sm: 'p-3',
		md: 'p-4 sm:p-5',
		lg: 'p-5 sm:p-7'
	} as const;
</script>

<div
	class={cn(
		'ticks rounded-[var(--radius-card)]',
		tone === 'quiet' && 'bg-card',
		paddings[padding],
		className
	)}
>
	{@render children()}
</div>
