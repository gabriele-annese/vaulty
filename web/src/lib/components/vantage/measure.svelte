<script lang="ts">
	// Una cifra letta come misura: tabulare, con l'unità un passo più piccola e smorzata dopo
	// uno spazio sottile. È la voce di Vantage — "quanto grande, quanto preciso, fra quanto" —
	// e tiene allineate le colonne di numeri nei registri del vault.
	import { cn } from '#lib/utils.ts';

	interface Props {
		value: string | number;
		/** L'unità: "min", "elementi", "KB", "giorni". Mai dentro `value`. */
		unit?: string;
		/** `lg` per una cifra che è il punto della schermata, non un dato di contorno. */
		size?: 'sm' | 'md' | 'lg';
		class?: string;
	}

	let { value, unit, size = 'md', class: className }: Props = $props();

	const sizes = {
		sm: 'text-sm',
		md: 'text-lg',
		lg: 'text-2xl'
	} as const;
</script>

<span class={cn('num text-foreground', sizes[size], className)}>
	{value}{#if unit}<span class="u">&thinsp;{unit}</span>{/if}
</span>
