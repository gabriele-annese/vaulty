<script lang="ts">
	// Un'unica coppia di ritagli reali (vaulty-mascotte.jpeg, ritagliato/sgrondato dallo sfondo
	// bianco in web/src/lib/assets/) riusata ovunque: niente generatore d'immagini disponibile,
	// quindi la "varietà" tra un punto e l'altro del sito viene da framing (full/bust), mood
	// (filtri CSS) e mirror — non da nuove pose disegnate.
	import mascotFull from '#lib/assets/mascot-full.png';
	import mascotBust from '#lib/assets/mascot-bust.png';
	import { cn } from '#lib/utils.ts';

	type Variant = 'full' | 'bust';
	type Mood = 'default' | 'sad' | 'muted' | 'scan';

	interface Props {
		variant?: Variant;
		mood?: Mood;
		mirror?: boolean;
		class?: string;
	}

	let { variant = 'bust', mood = 'default', mirror = false, class: className }: Props = $props();

	const sources: Record<Variant, string> = {
		full: mascotFull,
		bust: mascotBust
	};

	// sad: desaturare spegne anche il bagliore arancione degli occhi (si legge come
	// "spento/sconfitto"), pensato per errori/link scaduti. muted: solo opacità ridotta, per
	// stati vuoti neutri dove non è successo nulla di sbagliato. scan: il trattamento
	// fotografico di Vantage (contrasto appena alzato, saturazione tolta quasi del tutto)
	// porta il PNG dentro la tavolozza acciaio del tema, così l'arancione del marchio non
	// compete col segnale lime in uno stato vuoto — il colore pieno resta dove la mascotte è
	// davvero il soggetto.
	const moodClasses: Record<Mood, string> = {
		default: '',
		sad: 'grayscale opacity-60 -rotate-3',
		muted: 'opacity-70',
		scan: 'saturate-[0.18] contrast-[1.06] opacity-80'
	};
</script>

<img
	src={sources[variant]}
	alt=""
	aria-hidden="true"
	class={cn('pointer-events-none object-contain select-none', moodClasses[mood], mirror && 'scale-x-[-1]', className)}
/>
