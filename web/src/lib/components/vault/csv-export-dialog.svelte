<script lang="ts">
	// Esportazione delle credenziali in CSV (D40). Componente "muto" rispetto al vault, come
	// ItemForm e ItemViewDialog: non legge né decifra elementi: riceve i conteggi, verifica la
	// passphrase e, solo allora, chiama onConfirm — comporre il file e scaricarlo è del
	// chiamante, che gli elementi decifrati li ha già.
	//
	// Perché richiedere la passphrase se il vault è GIÀ sbloccato e questa non serve a
	// decifrare niente: l'export scrive password in chiaro su disco, fuori dalla cifratura di
	// Vaulty e per sempre. Una sessione lasciata aperta e sbloccata su un computer condiviso
	// non deve bastare a portarle via. La verifica è reale (Argon2id sul blob pk1. vero, vedi
	// verifyPassphrase in #lib/vault/unlock.ts), non un controllo di facciata.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Alert, AlertDescription, AlertTitle } from '#lib/components/ui/alert/index.ts';
	import Measure from '#lib/components/vantage/measure.svelte';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';
	import { NoIdentityError, verifyPassphrase } from '#lib/vault/unlock.ts';

	interface Props {
		open: boolean;
		/** Quante credenziali finiranno nel file. */
		credentialCount: number;
		/** Quanti elementi NON ci finiranno (testi e file): un CSV non li rappresenta. */
		excludedCount: number;
		/** Chiamata solo a passphrase verificata. Se lancia, l'errore è mostrato qui. */
		onConfirm: () => Promise<void> | void;
		onClose: () => void;
	}

	let { open = $bindable(), credentialCount, excludedCount, onConfirm, onClose }: Props = $props();

	let passphrase = $state('');
	let busy = $state(false);
	let errorMsg = $state<string | null>(null);

	// Il componente resta montato fra un'apertura e l'altra (stesso pattern di ItemForm): senza
	// questo, riaprire il dialogo mostrerebbe la passphrase ancora scritta nel campo.
	$effect(() => {
		if (!open) return;
		passphrase = '';
		busy = false;
		errorMsg = null;
	});

	async function submit() {
		errorMsg = null;
		if (passphrase === '') {
			errorMsg = 'Scrivi la passphrase del vault per confermare.';
			return;
		}
		busy = true;
		try {
			if (!(await verifyPassphrase(passphrase))) {
				errorMsg = 'Passphrase errata.';
				return;
			}
			await onConfirm();
			passphrase = '';
			open = false;
			onClose();
		} catch (err) {
			if (err instanceof NoIdentityError) {
				errorMsg = 'Non risulta nessuna identità crittografica per questo account.';
				return;
			}
			console.error('export CSV: fallito', err);
			errorMsg = 'Non è stato possibile completare l’esportazione. Riprova più tardi.';
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root bind:open onOpenChange={(o) => { if (!o) onClose(); }}>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>Esporta le credenziali in CSV</Dialog.Title>
			<Dialog.Description>
				Il file viene composto in questo browser, dalle credenziali già decifrate qui: non
				passa dal server.
			</Dialog.Description>
		</Dialog.Header>

		<!-- L'avviso dice cosa succede DAVVERO, senza giri di parole: è l'unico momento in cui
		     Vaulty produce qualcosa che non è più cifrato. -->
		<Alert variant="destructive">
			<TriangleAlertIcon />
			<AlertTitle>Le password usciranno in chiaro</AlertTitle>
			<AlertDescription>
				Il file CSV contiene ogni password leggibile, senza alcuna cifratura, e resta nella
				cartella dei download finché non lo elimini. Chi può leggere quel file può leggere
				tutte le tue credenziali.
			</AlertDescription>
		</Alert>

		<dl class="grid gap-4 sm:grid-cols-2">
			<div class="flex flex-col gap-1">
				<dt class="text-muted-foreground text-sm">Credenziali nel file</dt>
				<dd><Measure value={credentialCount} /></dd>
			</div>
			{#if excludedCount > 0}
				<div class="flex flex-col gap-1">
					<dt class="text-muted-foreground text-sm">Elementi non inclusi</dt>
					<dd><Measure value={excludedCount} unit="fra testi e file" /></dd>
				</div>
			{/if}
		</dl>

		{#if excludedCount > 0}
			<p class="text-muted-foreground text-sm">
				Un CSV sa rappresentare solo credenziali: i testi e i file restano nel vault e non
				finiscono nel file.
			</p>
		{/if}

		<form
			class="flex flex-col gap-2"
			onsubmit={(e) => {
				e.preventDefault();
				submit();
			}}
		>
			<Label for="export-passphrase">Passphrase del vault</Label>
			<Input
				id="export-passphrase"
				type="password"
				autocomplete="current-password"
				bind:value={passphrase}
				disabled={busy}
			/>
			<p class="text-muted-foreground text-sm">
				Richiesta perché il file esce dal perimetro cifrato: una sessione già aperta non
				basta.
			</p>
		</form>

		{#if errorMsg}
			<Alert variant="destructive"><AlertDescription>{errorMsg}</AlertDescription></Alert>
		{/if}

		<Dialog.Footer>
			<Button variant="outline" disabled={busy} onclick={() => { open = false; onClose(); }}>
				Annulla
			</Button>
			<Button disabled={busy || credentialCount === 0} onclick={submit}>
				{#if busy}
					<LoaderCircleIcon class="animate-spin" />
					Verifica in corso…
				{:else}
					Esporta {credentialCount === 1 ? 'la credenziale' : 'le credenziali'}
				{/if}
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
