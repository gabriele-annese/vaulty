<script lang="ts">
	import { Toaster as Sonner, type ToasterProps as SonnerProps } from "svelte-sonner";
	import Loader2Icon from '@lucide/svelte/icons/loader-2';
	import CircleCheckIcon from '@lucide/svelte/icons/circle-check';
	import OctagonXIcon from '@lucide/svelte/icons/octagon-x';
	import InfoIcon from '@lucide/svelte/icons/info';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';

	let { ...restProps }: SonnerProps = $props();
</script>

<!-- `theme` è fisso a dark: Vaulty non ha più un tema chiaro (vedi app.css), quindi non c'è
     nulla da osservare e mode-watcher è stato rimosso dal progetto.

     Le tre variabili di svelte-sonner (--normal-bg/-text/-border) stavano in un attributo
     style= inline, che la CSP di produzione (`style-src 'self'` senza 'unsafe-inline', vedi
     internal/api/middleware.go) scarta in silenzio: i toast prendevano i colori predefiniti
     della libreria, non quelli del tema. Ora stanno in app.css, su .toaster. -->
<Sonner
	theme="dark"
	class="toaster group"
	toastOptions={{
		classes: {
			toast: "cn-toast",
		},
	}}
	{...restProps}
>
	{#snippet loadingIcon()}
		<Loader2Icon class="size-4 animate-spin" />
	{/snippet}
	{#snippet successIcon()}
		<CircleCheckIcon class="size-4" />
	{/snippet}
	{#snippet errorIcon()}
		<OctagonXIcon class="size-4" />
	{/snippet}
	{#snippet infoIcon()}
		<InfoIcon class="size-4" />
	{/snippet}
	{#snippet warningIcon()}
		<TriangleAlertIcon class="size-4" />
	{/snippet}
</Sonner>
