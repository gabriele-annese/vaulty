<script lang="ts">
	// La firma del tema Vantage applicata a Vaulty: la mascotte non è appoggiata accanto al
	// tema, è la cosa che il tema misura. Il busto viene campionato pixel per pixel, i punti
	// opachi vengono avvolti su un cilindro e fatti ruotare lentamente mentre una sweep li
	// attraversa illuminandoli.
	//
	// Il ponte fra marchio e tema sta qui: i pixel ARANCIONI della mascotte (gli occhi, la
	// chiave, le cuciture della felpa) sono quelli che la sweep segna in LIME, cioè
	// "trovato / misurato / vivo" nel vocabolario di Vantage. L'arancione del marchio non
	// compete col segnale del tema: diventa il segnale del tema.
	//
	// Vincoli rispettati, tutti verificabili:
	// - CSP `style-src 'self'`: il canvas si dimensiona via proprietà width/height in JS, mai
	//   con un attributo style=. Le classi sono classi, non stili inline.
	// - Il colore passa sempre da un token (--point-lo/-mid/-hi, --color-signal), risolto a
	//   runtime da getComputedStyle: nessun letterale di colore in questo file.
	// - prefers-reduced-motion: un solo fotogramma, con la sweep ferma a metà scena.
	// - Senza JavaScript resta visibile il PNG sotto, che il canvas copre solo quando è pronto.
	// - Fuori schermo l'animazione si ferma (IntersectionObserver), non brucia batteria in una
	//   scheda dimenticata aperta.
	import { onMount } from 'svelte';
	import mascotBust from '#lib/assets/mascot-bust.png';
	import { cn } from '#lib/utils.ts';

	interface Props {
		/** Lato del canvas in pixel CSS. Il disegno si adatta, il campionamento no. */
		size?: number;
		/** Un punto ogni quanti pixel dell'immagine sorgente: più basso, più denso. */
		step?: number;
		class?: string;
	}

	let { size = 420, step = 3, class: className }: Props = $props();

	let canvas = $state<HTMLCanvasElement | null>(null);
	let pronto = $state(false);

	type Punto = {
		/** Coordinate dell'oggetto, centrate in 0 e normalizzate in circa [-0.5, 0.5]. */
		x: number;
		y: number;
		z: number;
		/** Indice nella palette per altezza/luminanza, 0 = scuro, 2 = chiaro. */
		h: number;
		/** Vero per i pixel arancioni della mascotte: è ciò che la sweep "trova". */
		trovato: boolean;
	};

	/**
	 * Distance transform di chamfer (3-4) sulla maschera di opacità: per ogni pixel dentro la
	 * sagoma, quanto dista dal bordo più vicino. È quello che dà VOLUME a un PNG piatto —
	 * il muso, al centro della sagoma, sporge; le orecchie e le dita, vicine al bordo, no.
	 *
	 * Senza questo passaggio l'unica profondità disponibile sarebbe la luminanza, e ruotando
	 * l'oggetto si appiattirebbe di taglio: un foglio che gira, non una cosa scansionata.
	 */
	function distanzaDalBordo(opaco: Uint8Array, w: number, h: number): Float32Array {
		const INF = 1e9;
		const d = new Float32Array(w * h);
		for (let i = 0; i < d.length; i++) d[i] = opaco[i] ? INF : 0;

		for (let y = 0; y < h; y++) {
			for (let x = 0; x < w; x++) {
				const i = y * w + x;
				if (d[i] === 0) continue;
				let m = d[i];
				if (y > 0) {
					m = Math.min(m, d[i - w] + 3);
					if (x > 0) m = Math.min(m, d[i - w - 1] + 4);
					if (x < w - 1) m = Math.min(m, d[i - w + 1] + 4);
				}
				if (x > 0) m = Math.min(m, d[i - 1] + 3);
				d[i] = m;
			}
		}
		for (let y = h - 1; y >= 0; y--) {
			for (let x = w - 1; x >= 0; x--) {
				const i = y * w + x;
				if (d[i] === 0) continue;
				let m = d[i];
				if (y < h - 1) {
					m = Math.min(m, d[i + w] + 3);
					if (x > 0) m = Math.min(m, d[i + w - 1] + 4);
					if (x < w - 1) m = Math.min(m, d[i + w + 1] + 4);
				}
				if (x < w - 1) m = Math.min(m, d[i + 1] + 3);
				d[i] = m;
			}
		}
		return d;
	}

	/** Risolve un colore di token in RGB dipingendolo davvero: così oklch() non va interpretato
	 *  a mano e il valore resta quello del token, qualunque formato abbia. */
	function risolviColore(ctx: CanvasRenderingContext2D, valore: string): [number, number, number] {
		ctx.clearRect(0, 0, 1, 1);
		ctx.fillStyle = valore.trim();
		ctx.fillRect(0, 0, 1, 1);
		const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
		return [r, g, b];
	}

	onMount(() => {
		const el = canvas;
		if (!el) return;

		const ctx0 = el.getContext('2d', { alpha: true });
		if (!ctx0) return;
		// Alias const dopo la guardia: dentro le funzioni annidate TypeScript non trasporta il
		// restringimento del tipo di `ctx0`, e ogni uso tornerebbe "possibly null".
		const ctx: CanvasRenderingContext2D = ctx0;

		const stile = getComputedStyle(document.documentElement);
		const sonda = document.createElement('canvas');
		sonda.width = 1;
		sonda.height = 1;
		const sondaCtx = sonda.getContext('2d', { willReadFrequently: true });
		if (!sondaCtx) return;

		const PALETTE = [
			risolviColore(sondaCtx, stile.getPropertyValue('--point-lo')),
			risolviColore(sondaCtx, stile.getPropertyValue('--point-mid')),
			risolviColore(sondaCtx, stile.getPropertyValue('--point-hi'))
		] as const;
		const LIME = risolviColore(sondaCtx, stile.getPropertyValue('--color-signal'));

		const ridottoMovimento = window.matchMedia('(prefers-reduced-motion: reduce)');

		let punti: Punto[] = [];
		let raf = 0;
		let visibile = true;
		let avvio = 0;

		// Vantage prescrive un giro completo dell'oggetto in 70s. Qui l'oggetto oscilla di ±26°
		// invece di girare: una mascotte è riconoscibile da UN lato solo, e una rivoluzione
		// intera la terrebbe di spalle per metà del tempo, proprio sulla pagina che la presenta
		// a chi non la conosce. L'oscillazione mantiene quello che il giro serviva a mostrare —
		// il volume, la parallasse, il fatto che sia una cosa misurata e non un'immagine —
		// senza perdere il soggetto. Deroga dichiarata nello stamp del tema.
		const AMPIEZZA = (26 * Math.PI) / 180;
		const PERIODO_GIRO = 70_000;
		const PERIODO_SWEEP = 7_000; // la sweep passa ogni 7s
		const FPS = 30; // il giro è lentissimo: 30fps bastano e dimezzano il lavoro per frame

		function campiona(img: HTMLImageElement) {
			const w = img.naturalWidth;
			const h = img.naturalHeight;
			const off = document.createElement('canvas');
			off.width = w;
			off.height = h;
			const offCtx = off.getContext('2d', { willReadFrequently: true });
			if (!offCtx) return;
			offCtx.drawImage(img, 0, 0);
			const dati = offCtx.getImageData(0, 0, w, h).data;

			const opaco = new Uint8Array(w * h);
			for (let i = 0; i < w * h; i++) opaco[i] = dati[i * 4 + 3] >= 128 ? 1 : 0;
			const dist = distanzaDalBordo(opaco, w, h);
			let distMax = 0;
			for (let i = 0; i < dist.length; i++) if (dist[i] > distMax) distMax = dist[i];
			if (distMax === 0) return;

			const raccolti: Punto[] = [];
			for (let y = 0; y < h; y += step) {
				for (let x = 0; x < w; x += step) {
					const i = y * w + x;
					if (!opaco[i]) continue; // fuori dalla sagoma ritagliata

					const r = dati[i * 4];
					const g = dati[i * 4 + 1];
					const b = dati[i * 4 + 2];
					const lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;

					// Arancione del marchio, nella sua versione più accesa: gli occhi, la chiave,
					// il profilo del cappuccio. È ciò che la sweep segnerà in lime.
					//
					// La soglia è volutamente stretta. Con un test più largo (r>140) finiscono
					// dentro anche le cuciture scure della felpa, cioè il 7,7% dei punti sparso
					// su tutta la sagoma: il risultato non è un segnale, è una mascotte
					// screziata di verde. Vantage ne ammette uno solo e non più grande di una
					// pillola, quindi qui si resta sull'1,1% — gli occhi e la chiave, e basta.
					const trovato = r > 230 && r - b > 150 && r - g > 115;
					const h3 = lum < 0.3 ? 0 : lum < 0.6 ? 1 : 2;

					// La radice arrotonda il profilo: il guscio bomba verso il centro della
					// sagoma invece di salire a cono. Lo spessore è contenuto rispetto alla
					// larghezza: la mascotte è un disegno piatto, e un volume troppo profondo la
					// trasforma in un masso indistinto invece di darle rilievo.
					const spessore = Math.sqrt(dist[i] / distMax) * 0.2;

					const px = x / w - 0.5;
					const py = y / h - 0.5;

					// Due gusci, davanti e dietro, come due passate di uno scanner attorno
					// all'oggetto. Il guscio posteriore è campionato più rado: non si vede quasi
					// mai per intero e raddoppiare i punti costerebbe il doppio per nulla.
					raccolti.push({ x: px, y: py, z: spessore, h: h3, trovato });
					if ((x + y) % (step * 2) === 0) {
						raccolti.push({ x: px, y: py, z: -spessore, h: h3, trovato });
					}
				}
			}
			punti = raccolti;
		}

		function disegna(t: number) {
			if (!canvas) return;
			const lato = canvas.width;
			const c = lato / 2;
			// Il fattore tiene conto della prospettiva (scala ~0.48 al centro): così l'oggetto
			// riempie il riquadro senza uscirne quando ruota.
			const R = lato * 1.42;

			ctx.clearRect(0, 0, lato, lato);

			const giro = Math.sin((t / PERIODO_GIRO) * Math.PI * 2) * AMPIEZZA;
			const sin = Math.sin(giro);
			const cos = Math.cos(giro);

			// La sweep è un piano che attraversa la scena in profondità, non una luce che
			// pulsa: avanza da dietro verso chi guarda e ricomincia.
			const sweepZ = ((t % PERIODO_SWEEP) / PERIODO_SWEEP) * 0.9 - 0.45;

			for (const p of punti) {
				// Rotazione attorno all'asse verticale: l'oggetto gira su se stesso.
				const xr = p.x * cos + p.z * sin;
				const zr = -p.x * sin + p.z * cos;

				// Prospettiva leggera: ciò che è davanti cresce un poco, ciò che è dietro cala.
				const scala = 1 / (2.1 - zr * 0.75);
				const sx = c + xr * R * scala;
				const sy = c + p.y * R * scala;

				// Dissolvenza in profondità: la faccia nascosta non sparisce di colpo, si
				// spegne. Niente linee fra i punti, niente glow: solo densità e luce.
				const profondita = (zr + 0.3) / 0.6; // ~[0, 1]
				let alpha = 0.24 + Math.max(0, Math.min(1, profondita)) * 0.76;

				// Quanto questo punto è vicino al piano che sta passando.
				const vicinanza = Math.max(0, 1 - Math.abs(zr - sweepZ) * 9);

				let [cr, cg, cb] = PALETTE[p.h];

				if (p.trovato) {
					// "Trovato" nel vocabolario di Vantage non è un lampo: è un segno che resta.
					// Il piano passa, e ciò che ha già attraversato rimane marcato in lime fino
					// alla passata successiva, che riparte da capo. Chi guarda vede una
					// misurazione che procede e lascia un esito, non una luce che pulsa.
					const marcato = zr <= sweepZ ? 1 : 0;
					const k = Math.max(vicinanza, marcato * 0.85);
					if (k > 0) {
						cr += (LIME[0] - cr) * k;
						cg += (LIME[1] - cg) * k;
						cb += (LIME[2] - cb) * k;
						alpha = Math.min(1, alpha + k * 0.45);
					}
				} else if (vicinanza > 0) {
					// Tutto il resto viene solo spinto verso il bianco dal passaggio.
					const k = vicinanza * 0.6;
					cr += (255 - cr) * k;
					cg += (255 - cg) * k;
					cb += (255 - cb) * k;
					alpha = Math.min(1, alpha + vicinanza * 0.22);
				}

				ctx.globalAlpha = alpha;
				ctx.fillStyle = `rgb(${cr | 0} ${cg | 0} ${cb | 0})`;
				const d = scala * lato * 0.006;
				ctx.fillRect(sx, sy, d, d);
			}
			ctx.globalAlpha = 1;
		}

		let ultimo = 0;
		function ciclo(ora: number) {
			if (!avvio) avvio = ora;
			if (ora - ultimo >= 1000 / FPS) {
				ultimo = ora;
				disegna(ora - avvio);
			}
			if (visibile && !ridottoMovimento.matches) raf = requestAnimationFrame(ciclo);
		}

		function riparti() {
			cancelAnimationFrame(raf);
			if (ridottoMovimento.matches) {
				// Un solo fotogramma, con la sweep ferma a metà scena: la scena resta leggibile
				// e nessuna informazione dipende dal movimento.
				disegna(PERIODO_SWEEP / 2);
				return;
			}
			raf = requestAnimationFrame(ciclo);
		}

		const osservatore = new IntersectionObserver(
			([voce]) => {
				visibile = voce.isIntersecting;
				if (visibile) riparti();
				else cancelAnimationFrame(raf);
			},
			{ threshold: 0 }
		);

		// Il canvas lavora in pixel del dispositivo: su uno schermo 2x i punti restano punti
		// invece di diventare quadratini sfocati. La dimensione in CSS la decide la classe.
		const dpr = Math.min(window.devicePixelRatio || 1, 2);
		el.width = Math.round(size * dpr);
		el.height = Math.round(size * dpr);

		const img = new Image();
		img.src = mascotBust;
		img.decoding = 'async';
		const quandoPronta = () => {
			campiona(img);
			if (punti.length === 0) return; // niente da mostrare: resta il PNG sotto
			pronto = true;
			osservatore.observe(el);
			riparti();
		};
		if (img.complete) quandoPronta();
		else img.addEventListener('load', quandoPronta, { once: true });

		ridottoMovimento.addEventListener('change', riparti);

		return () => {
			cancelAnimationFrame(raf);
			osservatore.disconnect();
			ridottoMovimento.removeEventListener('change', riparti);
		};
	});
</script>

<div class={cn('relative isolate', className)}>
	<!-- Il PNG è il contenuto reale: resta l'unica cosa visibile se JavaScript è spento o se
	     il campionamento non produce punti. Il canvas lo copre solo quando ha davvero qualcosa
	     da disegnare. -->
	<img
		src={mascotBust}
		alt=""
		aria-hidden="true"
		width={size}
		height={size}
		class={cn(
			'pointer-events-none h-full w-full object-contain select-none',
			pronto && 'invisible'
		)}
	/>
	<canvas
		bind:this={canvas}
		width={size}
		height={size}
		aria-hidden="true"
		class={cn('pointer-events-none absolute inset-0 h-full w-full', !pronto && 'invisible')}
	></canvas>
</div>
