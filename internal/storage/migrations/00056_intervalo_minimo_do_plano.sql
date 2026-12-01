-- +goose Up
-- Intervalo mínimo do plano grátis (D2 = a, PR 5): alvos de titular não
-- operador abaixo de 300 s sobem a 300. next_run_at fica: a próxima sonda sai
-- quando já ia sair, e as seguintes a cada 300 s.
-- targets tem FORCE ROW LEVEL SECURITY: sem um escopo, o UPDATE não enxerga
-- linha nenhuma e passa em silêncio. O do sondador abre targets
-- (targets_prober_select/update, 00004) e projects (projects_prober_select,
-- 00050); users não tem RLS.
SET LOCAL lock_timeout = '5s';
SELECT set_config('app.scope', 'prober', true);
UPDATE targets t SET interval_sec = 300
  FROM projects p JOIN users u ON u.id = p.titular_id
 WHERE p.id = t.project_id AND NOT u.is_operator AND t.interval_sec < 300;
SELECT set_config('app.scope', '', true);

-- +goose Down
-- Sem volta: o intervalo anterior não foi guardado (D2).
SET LOCAL lock_timeout = '5s';
SELECT 1;
