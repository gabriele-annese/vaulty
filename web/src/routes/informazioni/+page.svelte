<script lang="ts">
	// Pagina pubblica: spiega cosa fa Vaulty e perché esiste, a chi arriva da un link
	// condiviso senza sapere cosa sia. Nessuna guardia di sessione, come /login e /s/[id] —
	// se servisse un accesso per leggere a cosa serve il prodotto, la pagina sarebbe inutile.
	//
	// Nessun numero, nessuna citazione, nessun logo: tutto ciò che è scritto qui è una
	// proprietà verificabile del codice (docs/ARCHITETTURA.md, docs/FORMAT.md,
	// docs/THREAT_MODEL.md), non una promessa di marketing.
	import { Button } from '#lib/components/ui/button/index.ts';
	import PointCloud from '#lib/components/vantage/point-cloud.svelte';
	import SectionCut from '#lib/components/vantage/section-cut.svelte';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import { session } from '#lib/state/session.svelte.ts';

	// Le tre cose che Vaulty fa, nell'ordine in cui le si incontra usandolo.
	const capacita = [
		{
			titolo: 'Link che si autodistruggono',
			testo:
				'Condividi una password o un file con un link a lettura unica e scadenza scelta da te. Chi lo apre lo consuma: una seconda apertura fallisce sempre.'
		},
		{
			titolo: 'Vault personale',
			testo:
				'Una cassaforte cifrata per utente, sbloccata con una passphrase che conosci solo tu. Se la perdi, il contenuto è irrecuperabile: è una proprietà del progetto, non un limite da aggirare.'
		},
		{
			titolo: 'Vault aziendale',
			testo:
				'Una cassaforte condivisa fra i membri del gruppo, con ruoli distinti e rotazione della chiave quando qualcuno esce dal team.'
		}
	];
</script>

<div class="flex flex-col gap-16 py-4 sm:gap-24">
	<!-- Apertura: la porta blindata è la cosa misurata, il testo le sta accanto. Su schermo
	     stretto la nuvola passa sopra il testo e si rimpicciolisce, non sparisce: è il
	     soggetto della pagina. -->
	<section class="grid items-center gap-10 md:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)] md:gap-16">
		<PointCloud
			subject="vault"
			size={560}
			class="mx-auto aspect-square w-52 shrink-0 sm:w-72 md:mx-0 md:w-full md:max-w-[24rem]"
		/>

		<div class="flex flex-col items-start gap-6">
			<h1 class="text-hero max-w-none">Cos'è Vaulty</h1>
			<p class="lead text-muted-foreground">
				Un vault per password, segreti e file, che il server non è in grado di leggere.
				Tutto viene cifrato nel tuo browser prima di partire, e la chiave non lo lascia mai.
			</p>
			<p class="text-muted-foreground flex items-center gap-2 text-sm">
				<LiveDot label="Garanzia:" />
				Zero-knowledge per costruzione, non per promessa
			</p>
		</div>
	</section>

	<!-- Perché esiste. Il problema prima della soluzione: chi legge deve riconoscere la
	     propria situazione, non imparare un'architettura. -->
	<section class="flex flex-col gap-8">
		<div class="flex max-w-2xl flex-col gap-4">
			<h2>Perché esiste</h2>
			<p class="text-muted-foreground">
				Le password di un team finiscono quasi sempre nello stesso posto: una chat, una mail,
				un foglio condiviso. Restano lì per anni, leggibili da chiunque entri in
				quell'archivio, molto dopo che è servito mandarle.
			</p>
			<p class="text-muted-foreground">
				I gestori di password commerciali risolvono il problema ma ne aprono un altro: i
				segreti del tuo team stanno su un server di qualcun altro, e devi fidarti che chi lo
				amministra non possa leggerli.
			</p>
			<p class="text-muted-foreground">
				Vaulty è la terza via. Lo installi tu, su una macchina tua, e il server non ha
				comunque la capacità tecnica di leggere quello che custodisce. Non perché promette di
				non farlo: perché non riceve mai né il contenuto in chiaro né la chiave per aprirlo.
			</p>
		</div>

		<SectionCut height={72} class="max-w-3xl" />
	</section>

	<!-- Cosa fa. Tre pannelli a cornice: su mobile si impilano, da md: stanno in riga. -->
	<section class="flex flex-col gap-8">
		<h2>Cosa fa</h2>
		<div class="grid gap-5 md:grid-cols-3 md:gap-8">
			{#each capacita as c (c.titolo)}
				<Ticks class="flex flex-col gap-3">
					<h3>{c.titolo}</h3>
					<p class="text-muted-foreground text-sm">{c.testo}</p>
				</Ticks>
			{/each}
		</div>
	</section>

	<!-- La mascotte, qui come scansione del secondo oggetto: su /login presenta il prodotto,
	     qui chiude la spiegazione. Stessa materia, stesso lime, altro soggetto. -->
	<section class="grid items-center gap-10 md:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)] md:gap-16">
		<div class="flex flex-col items-start gap-6 md:order-1">
			<h2>Come funziona, in breve</h2>
			<p class="text-muted-foreground">
				La cifratura avviene nel browser. Per un link condiviso la chiave finisce nel
				frammento dell'indirizzo, la parte dopo il cancelletto, che il browser non invia mai
				al server in nessuna richiesta. Per i vault la chiave deriva dalla tua passphrase,
				che non viene mai trasmessa.
			</p>
			<p class="text-muted-foreground">
				Il server vede solo cifrato, lo conserva e lo cancella quando scade. È tutto quello
				che può fare, ed è il punto.
			</p>
			<div class="flex flex-wrap gap-3">
				{#if session.status === 'authenticated'}
					<Button href="/condividi" size="lg">Condividi un segreto</Button>
				{:else}
					<Button href="/auth/login" size="lg">Accedi</Button>
				{/if}
			</div>
		</div>

		<PointCloud
			size={560}
			class="mx-auto aspect-square w-48 shrink-0 sm:w-64 md:mx-0 md:w-full md:max-w-[22rem]"
		/>
	</section>
</div>
