#!/usr/bin/env bash
# Deploy di produzione con rollback automatico, pensato per girare SULL'HOST
# di destinazione (chiamato via SSH da .github/workflows/release.yml dopo
# l'approvazione manuale dell'ambiente "production" — vedi docs/DEPLOY.md).
#
# Principio: non ci si fida del solo "il container è partito" — si aspetta
# che l'healthcheck Docker del servizio "app" (cmd/server/healthcheck.go)
# riporti "healthy" entro un tempo ragionevole; se non succede, si torna
# all'immagine precedente invece di lasciare l'istanza rotta in produzione.
# Il tag precedente è letto direttamente dal container IN ESECUZIONE prima
# del deploy (non da un file a parte che potrebbe disallinearsi): è sempre
# "quello che stava davvero girando", per definizione.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

if [ -z "${VAULTY_IMAGE_TAG:-}" ]; then
	echo "Uso: VAULTY_IMAGE_TAG=<tag> ./deploy.sh" >&2
	exit 1
fi
if [ ! -f .env ]; then
	echo "deploy/.env non trovato: copia .env.example e compilalo prima (vedi docs/DEPLOY.md)." >&2
	exit 1
fi

COMPOSE=(docker compose -f compose.prod.yml --env-file .env)
HEALTH_RETRIES=12   # 12 * 5s = 60s: margine oltre a start_period (15s) dell'healthcheck in compose.prod.yml
HEALTH_INTERVAL=5

previous_tag=""
if "${COMPOSE[@]}" ps -q app >/dev/null 2>&1 && [ -n "$("${COMPOSE[@]}" ps -q app)" ]; then
	previous_image=$(docker inspect --format '{{.Config.Image}}' "$("${COMPOSE[@]}" ps -q app)")
	previous_tag="${previous_image##*:}"
	echo "Versione attualmente in esecuzione: ${previous_tag}"
else
	echo "Nessun deploy precedente rilevato (primo avvio di questo stack)."
fi

wait_healthy() {
	local attempt
	for ((attempt = 1; attempt <= HEALTH_RETRIES; attempt++)); do
		local status
		status=$("${COMPOSE[@]}" ps --format '{{.Health}}' app 2>/dev/null || echo "")
		if [ "$status" = "healthy" ]; then
			return 0
		fi
		echo "  healthcheck: ${status:-in avvio} (tentativo ${attempt}/${HEALTH_RETRIES})"
		sleep "$HEALTH_INTERVAL"
	done
	return 1
}

echo "Deploy di vaulty:${VAULTY_IMAGE_TAG}…"
export VAULTY_IMAGE_TAG
"${COMPOSE[@]}" pull app
# `|| true`: QUI, non altrove. Altri servizi (caddy) dipendono da "app"
# tramite `condition: service_healthy` — se "app" non diventa mai sano,
# `docker compose up -d` stesso può fallire SINCRONAMENTE con un errore di
# dipendenza, uscendo con stato diverso da zero PRIMA ancora che la logica
# di attesa/rollback sotto abbia la possibilità di intervenire. Con `set -e`
# attivo, quell'uscita fermerebbe lo script qui, saltando interamente il
# rollback automatico — esattamente il caso che questo script esiste per
# gestire. Il segnale che conta DAVVERO è lo stato di salute del container
# "app" (controllato da wait_healthy subito sotto), non il codice di uscita
# di questo comando.
"${COMPOSE[@]}" up -d || true

echo "Attesa che il nuovo container risulti 'healthy'…"
if wait_healthy; then
	echo "Deploy riuscito: vaulty:${VAULTY_IMAGE_TAG} è healthy."
	exit 0
fi

echo "Healthcheck MAI diventato 'healthy' entro $((HEALTH_RETRIES * HEALTH_INTERVAL))s." >&2
if [ -z "$previous_tag" ]; then
	echo "Nessuna versione precedente a cui tornare: il deploy resta nello stato fallito, intervento manuale necessario." >&2
	exit 1
fi

failed_tag="$VAULTY_IMAGE_TAG" # salvato PRIMA di riassegnare la variabile sotto per il rollback
echo "Rollback automatico a vaulty:${previous_tag}…" >&2
export VAULTY_IMAGE_TAG="$previous_tag"
"${COMPOSE[@]}" up -d || true
if wait_healthy; then
	echo "Rollback riuscito: vaulty:${previous_tag} è di nuovo healthy. Il deploy di ${failed_tag} resta fallito." >&2
else
	echo "ATTENZIONE: anche il rollback a ${previous_tag} non è tornato 'healthy'. Intervento manuale URGENTE." >&2
fi
exit 1
