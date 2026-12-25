<script lang="ts">
	// "A section cut" nel repertorio di Vantage: una fetta sottile presa attraverso la nuvola e
	// stesa per tutta la larghezza, come il profilo di un terreno rilevato. Qui fa da respiro
	// fra due bande — la variante economica della nuvola, dove un canvas animato sarebbe
	// sproporzionato (pagina pubblica del segreto, pagina di errore).
	//
	// Nessuna cifra chiamata a lato: il tema le prevede, ma sarebbero numeri inventati, e una
	// misura inventata non si disegna. Il profilo è deterministico (seme fisso), così non
	// "balla" fra un caricamento e l'altro.
	import { onMount } from 'svelte';
	import { cn } from '#lib/utils.ts';

	interface Props {
		height?: number;
		class?: string;
	}

	let { height = 56, class: className }: Props = $props();

	let canvas = $state<HTMLCanvasElement | null>(null);

	// Generatore deterministico: stesso profilo a ogni visita, nessuna dipendenza esterna.
	function rng(seme: number): () => number {
		let s = seme;
		return () => {
			s = (s * 1664525 + 1013904223) % 4294967296;
			return s / 4294967296;
		};
	}

	onMount(() => {
		const el = canvas;
		if (!el) return;
		const ctx = el.getContext('2d');
		if (!ctx) return;

		function disegna() {
			if (!el || !ctx) return;
			const larghezza = Math.max(1, Math.round(el.clientWidth));
			el.width = larghezza;
			el.height = height;

			const stile = getComputedStyle(document.documentElement);
			const lo = stile.getPropertyValue('--point-lo').trim();
			const mid = stile.getPropertyValue('--point-mid').trim();

			ctx.clearRect(0, 0, larghezza, height);

			const casuale = rng(20261225);
			// Due onde sovrapposte danno un profilo che non legge né come rumore né come un
			// grafico: una superficie rilevata.
			for (let x = 0; x < larghezza; x += 2) {
				const base =
					Math.sin(x / 90) * 0.3 + Math.sin(x / 31 + 1.7) * 0.18 + Math.sin(x / 13) * 0.07;
				const superficie = height * 0.55 - base * height * 0.4;
				const quanti = 2 + Math.floor(casuale() * 4);
				for (let n = 0; n < quanti; n++) {
					const y = superficie + casuale() * (height - superficie) * 0.9;
					ctx.globalAlpha = 0.3 + (1 - y / height) * 0.5;
					ctx.fillStyle = n === 0 ? mid : lo;
					ctx.fillRect(x, y, 1.6, 1.6);
				}
			}
			ctx.globalAlpha = 1;
		}

		disegna();
		const osservatore = new ResizeObserver(disegna);
		osservatore.observe(el);
		return () => osservatore.disconnect();
	});
</script>

<canvas
	bind:this={canvas}
	aria-hidden="true"
	class={cn('pointer-events-none block w-full', className)}
></canvas>
