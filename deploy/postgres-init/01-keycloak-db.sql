-- Eseguito SOLO alla primissima inizializzazione del data directory di
-- Postgres (convenzione dell'immagine ufficiale: tutto quello che sta in
-- /docker-entrypoint-initdb.d/ gira una volta sola, su un volume vuoto —
-- vedi deploy/compose.prod.yml). Crea un secondo database, separato da
-- "vaulty" (che POSTGRES_DB crea già da solo), per Keycloak: stesso
-- Postgres, stesso ruolo applicativo, dati comunque isolati per database —
-- un dump/restore di uno dei due non tocca l'altro.
CREATE DATABASE keycloak OWNER vaulty;
