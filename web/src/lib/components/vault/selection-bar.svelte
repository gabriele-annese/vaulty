<script lang="ts">
	// Barra che compare solo quando c'è una selezione attiva (D41): dice quanti elementi sono
	// selezionati e offre le azioni che hanno senso su più elementi insieme — condividerli in un
	// link solo, esportarli in CSV.
	//
	// Componente di sola presentazione, come VaultToolbar: non conosce né la selezione né il
	// vault, riceve il conteggio e chiama gli handler.
	import { Button } from '#lib/components/ui/button/index.ts';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import Share2Icon from '@lucide/svelte/icons/share-2';
	import DownloadIcon from '@lucide/svelte/icons/download';
	import XIcon from '@lucide/svelte/icons/x';

	interface Props {
		count: number;
		/** Quante delle voci selezionate sono credenziali: sotto l'una, l'export CSV non ha senso. */
		credentialCount: number;
		busy?: boolean;
		onShare: () => void;
		onExportCsv: () => void;
		onClear: () => void;
	}

	let { count, credentialCount, busy = false, onShare, onExportCsv, onClear }: Props = $props();
</script>

{#if count > 0}
	<!-- flex-wrap come il gruppo azioni di VaultToolbar: su schermo stretto conteggio e azioni
	     finiscono su righe separate invece di far scorrere la pagina in orizzontale. -->
	<Ticks padding="sm" class="flex flex-wrap items-center justify-between gap-3">
		<span class="num text-sm">
			{count}<span class="u">&thinsp;{count === 1 ? 'elemento selezionato' : 'elementi selezionati'}</span>
		</span>
		<div class="flex flex-wrap items-center gap-2">
			<Button size="sm" disabled={busy} onclick={onShare}>
				<Share2Icon />
				Condividi
			</Button>
			{#if credentialCount > 0}
				<Button variant="outline" size="sm" disabled={busy} onclick={onExportCsv}>
					<DownloadIcon />
					Esporta CSV
				</Button>
			{/if}
			<Button variant="ghost" size="sm" disabled={busy} onclick={onClear}>
				<XIcon />
				Annulla
			</Button>
		</div>
	</Ticks>
{/if}
