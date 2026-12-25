<script lang="ts" module>
	import { type VariantProps, tv } from "tailwind-variants";
	import { cn, type WithElementRef } from "#lib/utils.js";
	import type { HTMLAnchorAttributes, HTMLButtonAttributes } from "svelte/elements";

	export const buttonVariants = tv({
		base: "focus-visible:border-ring focus-visible:ring-ring/50 aria-invalid:ring-destructive/20 aria-invalid:border-destructive rounded-pill border border-transparent bg-clip-padding text-sm font-normal focus-visible:ring-3 aria-invalid:ring-3 active:not-aria-[haspopup]:translate-y-px [&_svg:not([class*='size-'])]:size-4 group/button inline-flex shrink-0 items-center justify-center whitespace-nowrap transition-[color,background-color,border-color,opacity] outline-none select-none disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0",
		variants: {
			variant: {
				// Vantage ha due soli bottoni: la pillola lime per l'azione primaria e la
				// pillola hairline per tutto il resto. Il lime non si allarga mai oltre una
				// pillola, e non tinge mai un hover (per questo l'hover della secondaria resta
				// un cambio di tratto, non un riempimento).
				default: "bg-primary text-primary-foreground hover:bg-[var(--color-signal-hi)]",
				// Bordo vero, non un\'ombra inset: Tailwind compone box-shadow con le sue
				// variabili di ring, e un\'ombra arbitraria qui viene semplicemente scartata
				// (verificato in un browser: boxShadow calcolato completamente trasparente,
				// bottone senza alcun contorno).
				outline: "bg-transparent text-foreground border-[var(--color-rule-2)] hover:border-[var(--color-ink-3)] aria-expanded:bg-secondary",
				secondary: "bg-secondary text-secondary-foreground hover:bg-[color-mix(in_oklch,var(--secondary),var(--foreground)_6%)] aria-expanded:bg-secondary aria-expanded:text-secondary-foreground",
				ghost: "hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary aria-expanded:text-foreground",
				destructive: "bg-transparent text-destructive border-[color-mix(in_oklch,var(--destructive),transparent_55%)] hover:bg-destructive/12 hover:border-destructive focus-visible:ring-destructive/30",
				link: "rounded-none text-primary underline-offset-4 hover:underline",
			},
			size: {
				// Ogni altezza/dimensione qui è responsive (comoda per un dito su schermo
				// stretto, compatta da `sm:` in su): il brief chiede touch target di almeno
				// 44px, ma applicarlo anche su desktop appesantirebbe inutilmente toolbar dense
				// pensate per mouse/trackpad — `sm:` (640px) è lo stesso spartiacque già usato
				// altrove in questo file (Input, select nativi) per la stessa distinzione.
				default: "h-11 sm:h-10 gap-1.5 px-4 in-data-[slot=button-group]:rounded-md has-data-[icon=inline-end]:pr-2 has-data-[icon=inline-start]:pl-2",
				xs: "h-6 gap-1 rounded-[min(var(--radius-md),8px)] px-2 text-xs in-data-[slot=button-group]:rounded-md has-data-[icon=inline-end]:pr-1.5 has-data-[icon=inline-start]:pl-1.5 [&_svg:not([class*='size-'])]:size-3",
				sm: "h-10 sm:h-8 gap-1 px-3 in-data-[slot=button-group]:rounded-md has-data-[icon=inline-end]:pr-1.5 has-data-[icon=inline-start]:pl-1.5",
				lg: "h-12 gap-1.5 px-6 has-data-[icon=inline-end]:pr-2 has-data-[icon=inline-start]:pl-2",
				icon: "size-11 sm:size-9",
				"icon-xs": "size-9 sm:size-6 rounded-[min(var(--radius-md),8px)] in-data-[slot=button-group]:rounded-md [&_svg:not([class*='size-'])]:size-3",
				"icon-sm": "size-10 sm:size-8 rounded-[min(var(--radius-md),10px)] in-data-[slot=button-group]:rounded-md",
				"icon-lg": "size-12 sm:size-10",
			},
		},
		defaultVariants: {
			variant: "default",
			size: "default",
		},
	});

	export type ButtonVariant = VariantProps<typeof buttonVariants>["variant"];
	export type ButtonSize = VariantProps<typeof buttonVariants>["size"];

	export type ButtonProps = WithElementRef<HTMLButtonAttributes> &
		WithElementRef<HTMLAnchorAttributes> & {
			variant?: ButtonVariant;
			size?: ButtonSize;
		};
</script>

<script lang="ts">
	let {
		class: className,
		variant = "default",
		size = "default",
		ref = $bindable(null),
		href = undefined,
		type = "button",
		disabled,
		children,
		...restProps
	}: ButtonProps = $props();
</script>

{#if href}
	<a
		bind:this={ref}
		data-slot="button"
		class={cn(buttonVariants({ variant, size }), className)}
		href={disabled ? undefined : href}
		aria-disabled={disabled}
		role={disabled ? "link" : undefined}
		tabindex={disabled ? -1 : undefined}
		{...restProps}
	>
		{@render children?.()}
	</a>
{:else}
	<button
		bind:this={ref}
		data-slot="button"
		class={cn(buttonVariants({ variant, size }), className)}
		{type}
		{disabled}
		{...restProps}
	>
		{@render children?.()}
	</button>
{/if}
