-- 0002_vault_member_roles.sql — ruoli nel vault aziendale (amministratore,
-- collaboratore, lettore), vedi .plan/DECISIONS.md D38.
--
-- Stesso formato goose di 0001_initial.sql: i due marcatori sotto delimitano
-- le due metà del file (la parte eseguita quando si applica la migrazione, e
-- quella eseguita quando la si fa retrocedere) — descritti qui a parole
-- invece che per esteso, per lo stesso motivo spiegato nel commento di testa
-- di quel file: goose scansiona ogni riga che inizia con "--" in cerca del
-- proprio marcatore, e scriverlo due volte in prosa farebbe fallire il
-- parsing.

-- +goose Up

ALTER TABLE vault_members
    ADD COLUMN role text NOT NULL DEFAULT 'collaborator'
        CHECK (role IN ('admin', 'collaborator', 'reader'));

-- Backfill: promuove ad admin chi risulta created_by della prima versione
-- di chiave (MIN(created_at) in vault_key_versions) per ciascun vault
-- company già esistente — altrimenti ogni installazione già in produzione
-- si ritroverebbe con ZERO admin subito dopo l'upgrade.
UPDATE vault_members vm
SET role = 'admin'
FROM (
    SELECT DISTINCT ON (vkv.vault_id) vkv.vault_id, vkv.created_by
    FROM vault_key_versions vkv
    ORDER BY vkv.vault_id, vkv.created_at ASC
) first_version
WHERE vm.vault_id = first_version.vault_id
  AND vm.user_id = first_version.created_by;

-- +goose Down
ALTER TABLE vault_members DROP COLUMN role;
