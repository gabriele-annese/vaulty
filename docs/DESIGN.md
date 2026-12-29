# Sistema di design

Il frontend di Vaulty segue il tema **Vantage** della skill Hallmark, applicato come
redesign completo il 2026-12-26. Questo documento è il sistema bloccato: una pagina nuova
lo legge e non diverge. Il "perché" delle scelte sta in `.plan/DECISIONS.md` (D27-D30).

## Il materiale

Cattura di rilievo di notte. Fondo blu-nero, inchiostro acciaio, un oggetto reso come
decine di migliaia di punti misurati che si muovono lentamente mentre una sweep li
attraversa e li illumina. Attorno, l'interfaccia è silenziosa come uno strumento:
Geologica con gli angoli affilati, cornici hairline che marcano solo i quattro angoli,
cifre con la loro unità. **Un unico segnale lime**, che significa una cosa sola: trovato,
misurato, vivo.

Non è una rete di particelle, non è una pagina cyber al neon, non è un cruscotto di
riquadri luminosi.

Dial dichiarati: `vantage: object/steel` (un oggetto singolo, tavolozza acciaio).

## Token

Sorgente unica: `web/src/tokens.css`, generato da Hallmark e poi adattato. Non si scrive
mai un colore o un font fuori da lì.

Due token sono stati rinominati rispetto allo scaffold, perché shadcn-svelte usa gli stessi
nomi con un significato diverso:

| Hallmark | Qui | Perché |
|---|---|---|
| `--color-accent` | `--color-signal` | Per shadcn `accent` è la superficie di hover; per Vantage è il segnale lime |
| `--color-muted` | `--color-ink-3` | Per shadcn `muted` è uno sfondo quieto; per Vantage è l'inchiostro smorzato |

`web/src/app.css` contiene il **ponte**: le variabili che i componenti shadcn già
installati leggono (`--background`, `--primary`, `--border`, …) non hanno un valore
proprio, puntano ai token di Vantage. Per ritematizzare tutte e undici le primitive basta
cambiare lì.

Regole da non rompere:

- `@theme static` ospita colori, font, dimensioni di testo, raggi, ombre, easing: così
  ognuno è sia utility Tailwind sia variabile CSS.
- Mai un token `--spacing-<nome>`: Tailwind dimensiona `w-`, `max-w-`, `p-`, `gap-` da quel
  namespace, e `--spacing-xl: 40px` trasformerebbe `max-w-xl` in 40 pixel.
- Niente classe `.dark`, niente `@custom-variant dark`: Vaulty ha un solo tema.

## Tipografia

**Geologica**, self-hosted in `web/static/fonts/` (subset latin e latin-ext, licenza
OFL-1.1). Mai da Google Fonts: la CSP di produzione è `font-src 'self'`.

- Titoli: peso 300, `font-variation-settings: "SHRP" 100` (angoli affilati),
  `letter-spacing: -0.035em`, frase minuscola.
- Corpo: peso 300, `"SHRP" 0`, interlinea 1.6, colore `--color-ink-2`.
- Misure: classe `.num`, cifre tabulari, unità un passo più piccola in `--color-ink-3`
  (componente `vantage/measure.svelte`). Ogni numero che si legge come misura va così.
- Scala fissa a ratio 1.2 sulle schermate applicative. L'unica eccezione è `--text-hero`,
  fluido, riservato a `/login` e `/s/[id]`, che si leggono invece di usarle.
- Monospace solo dove è funzionale: il contenuto dei segreti e delle password, dove `l`,
  `1` e `I` vanno distinte. Mai per un'etichetta.

## Superfici

- **Il contenitore primario non è una Card**: è `vantage/ticks.svelte`, una cornice
  hairline disegnata solo ai quattro angoli. La `Card` resta per il poco che ha bisogno del
  suo riempimento, come l'unica operazione irreversibile di Impostazioni.
- Profondità piatta: si distingue per chiarezza del fondo (`paper`, `paper-2`, `paper-3`),
  mai con un'ombra. `--shadow-card: none`.
- Due pannelli a cornice affiancati vogliono almeno `gap-8`: con meno, i tick interni si
  avvicinano e leggono come un unico riquadro rotto.

## Il segnale lime

Marca ciò che è trovato, vivo o primario. Mai un titolo, mai un riempimento più grande di
una pillola, mai un hover.

Nell'app significa esattamente tre cose:

1. l'azione primaria (la pillola `Button variant="default"`);
2. lo stato del vault nella barra, e lo stato di un link appena creato
   (`vantage/live-dot.svelte`);
3. il conteggio dei risultati di una ricerca, che è l'unico punto dove "trovato" è
   letterale.

Il colore non porta mai l'informazione da solo: accanto al punto lime c'è sempre una parola.

## La nuvola di punti

`vantage/point-cloud.svelte` è la firma. Ha due soggetti, scelti con la prop `subject`.

**`mascot`** (default) campiona `mascot-bust.png`, ricava il volume con una distance
transform di chamfer sulla sagoma, dispone due gusci di punti e li fa oscillare mentre una
sweep li attraversa. I pixel **arancioni** del marchio (gli occhi, la chiave) sono quelli
che la sweep marca in **lime**: è il ponte fra la mascotte e il tema, e il motivo per cui
l'arancione del marchio non compete col segnale. Si usa su `/login`, su `/s/[id]` e in
chiusura di `/informazioni`.

**`vault`** genera invece i punti di una porta blindata — anello esterno, faccia a cupola,
cerchi incisi, otto raggi, corona di bulloni, volantino — senza alcun asset: la porta è
descritta da geometria, e un PNG sarebbe solo un modo più pesante di dire la stessa cosa a
una risoluzione fissa. Qui il punto "trovato" è **solo il mozzo** del volantino, non tutto
il volantino: il segnale indica il punto che apre la porta, non colora la porta. Si usa in
apertura di `/informazioni`. Non ha un PNG di riserva: senza JavaScript non c'è nulla da
mostrare al posto suo.

Vincoli:

- Il canvas si dimensiona via proprietà `width`/`height` in JS, **mai** con un attributo
  `style=`: la CSP è `style-src 'self'`.
- Il colore passa sempre da un token, risolto a runtime con `getComputedStyle`.
- `prefers-reduced-motion: reduce` disegna **un solo fotogramma** con la sweep ferma.
- Fuori schermo l'animazione si ferma (`IntersectionObserver`).
- Senza JavaScript resta visibile il PNG sotto.
- **Mai la nuvola sotto testo corrente o dietro un modulo.** È un divieto del tema.

**Deroga dichiarata**: Vantage prescrive un giro completo in 70 secondi. Qui l'oggetto
oscilla di ±26°, perché una mascotte è riconoscibile da un lato solo e un giro intero la
terrebbe di spalle per metà del tempo, proprio sulla pagina che la presenta a chi non la
conosce. La deroga è a verbale nello stamp in testa ad `app.css`.

## Ambito per rotta

Hallmark distingue pagine da schermate applicative, e le regole cambiano.

| Rotta | Ambito |
|---|---|
| `/login`, `/s/[id]`, `/informazioni`, pagina di errore | pagina: hanno un titolo grande, respirano, si leggono |
| `/condividi`, `/vault/*`, `/impostazioni` | schermata applicativa: densità, nessun hero, nessun budget di parole |

Sulle schermate applicative restano vincolanti token, contrasto, focus, i quattro stati di
ogni regione che carica dati, il divieto di etichette in maiuscolo spaziato e di cifre
inventate.

## Il contenitore

**Una sola ricetta**, `.app-container` in `app.css`, applicata nel `<main>` e nella barra di
`routes/+layout.svelte`. Nessuna pagina ne aggiunge uno proprio: prima della ricomposizione
la larghezza del contenuto saltava fra 512, 672 e 896 pixel passando da una sezione
all'altra. A schermi larghi crescono i margini, non la misura.

## I modali

Un solo posto definisce la misura: `ui/dialog/dialog-content.svelte`. Il predefinito è
`sm:max-w-md` (448px) e **va bene per tutto ciò che si compila** — un form, una conferma, una
cartella da rinominare.

Due dialoghi derogano, e solo per un motivo preciso: mostrano valori lunghi e **non
modificabili**, che vanno letti per intero.

| Dialogo | Misura | Perché |
|---|---|---|
| dettaglio di un elemento | `sm:max-w-lg lg:max-w-2xl` | un URL intero, una password, una nota |
| import CSV | `sm:max-w-lg lg:max-w-2xl` | una riga per campo con il suo selettore, più l'anteprima |

Questa deroga **non contraddice** "a schermi larghi crescono i margini, non la misura": quella
regola governa `.app-container`, cioè la colonna di lettura di una pagina. Un modale è un
oggetto che si apre sopra, dimensionato dal suo contenuto.

**Regola non negoziabile per ogni dialogo futuro**: `Dialog.Content` è un `grid`, e la sua
colonna è fissata a `minmax(0,1fr)`. Non toglierlo. Senza, la traccia implicita `auto` prende
come base la min-content contribution del contenuto, e un qualunque testo con `white-space:
nowrap` — cioè **qualunque campo con `truncate`** — la gonfia fino alla larghezza intera della
stringa, producendo una barra di scorrimento orizzontale dentro il modale. Il tranello è che
`truncate` sembra proteggere: azzera il minimo automatico di shrink di un item **flex**, non la
min-content contribution di una traccia **grid**. Vedi `docs/DEBUG.md`.

Per i valori lunghi dentro un modale preferisci `wrap-anywhere` a `truncate`: un URL va letto,
non tagliato.

## Stati

Ogni regione che carica dati ha quattro stati: in corso, vuota, errore, piena. I primi tre
passano da `vantage/state-panel.svelte` — prima erano copiati parola per parola in due
pagine, più lo stesso spinner in altri cinque punti.

## Vincoli di piattaforma

Valgono su ogni modifica futura, e sono gli stessi che hanno guidato questo redesign.

1. **`style-src 'self'` senza `'unsafe-inline'`.** Nessun attributo `style=`, nessun
   CSS-in-JS, nessuna primitiva posizionata da Floating UI. È il motivo per cui esiste
   `segmented-control.svelte` invece di un toggle group di bits-ui.
2. **`font-src 'self'`.** Ogni webfont va in `web/static/fonts/`.
3. **Target di tocco ≥ 44px sotto `sm:`**, codificato nelle varianti di `button`, `input` e
   del controllo segmentato. La variante `size="sm"` (40px) è riservata alle toolbar dense.
4. **`prefers-reduced-motion`** è neutralizzato globalmente in `base.css`: nessuna
   informazione può dipendere dal movimento.
5. I commenti di questo codice documentano bug reali verificati in un browser. Vanno
   riportati insieme al codice che spiegano.

## Verifica

```bash
npm --prefix web run check     # svelte-check
npm --prefix web test          # unità
npm --prefix web run e2e       # Playwright
make build                     # frontend + binario Go

# Hallmark, dal confronto col registro del "prima":
node <skill>/scripts/sloplint.mjs web/src --genre modern-minimal --scope app --kept
```
