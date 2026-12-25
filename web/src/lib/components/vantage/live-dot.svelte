<script lang="ts">
	// Il segnale lime, e nient'altro. Nel vocabolario di Vantage il lime significa una cosa
	// sola: trovato, misurato, vivo. Questo punto marca una riga o uno stato REALE (il vault
	// sbloccato, l'elemento appena decifrato, la rotazione in corso) — non è un pallino di
	// stato decorativo da spargere accanto alle etichette.
	//
	// Il colore non è mai l'unico portatore dell'informazione: chi lo usa gli affianca sempre
	// una parola, e il testo per i lettori di schermo vive qui dentro.
	import { cn } from '#lib/utils.ts';

	interface Props {
		on?: boolean;
		/** Letto dagli screen reader al posto del colore. */
		label: string;
		class?: string;
	}

	let { on = true, label, class: className }: Props = $props();
</script>

<span
	class={cn(
		'inline-block size-1.5 shrink-0 rounded-full',
		on ? 'bg-primary' : 'bg-[var(--color-rule-2)]',
		className
	)}
>
	<span class="visually-hidden">{label}</span>
</span>
