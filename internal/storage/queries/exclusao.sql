-- Os vínculos da pessoa, para a prévia e a exclusão da conta. Escopo do
-- usuário: project_members_own_select e projects_member_select. Sem o filtro
-- de suspensão do titular (ver MembershipRoleForAccountDeletion).
-- name: ListMembershipsForAccountDeletion :many
SELECT p.id, p.name, p.is_default,
       (p.titular_id = m.user_id)::boolean AS is_titular,
       (p.pending_titular_id IS NOT NULL)::boolean AS transfer_pending
  FROM project_members m JOIN projects p ON p.id = m.project_id
 WHERE m.user_id = sqlc.arg(user_id)
 ORDER BY p.id;

-- D4: os canais de e-mail que ela criou no projeto do escopo.
-- name: ListEmailChannelsCreatedBy :many
SELECT id, config_enc FROM notif_channels
 WHERE project_id = sqlc.arg(project_id)::uuid AND user_id = sqlc.arg(user_id)::uuid AND kind = 'email';

-- CAS da senha e a remoção numa linha só: 0 linhas = a senha mudou depois de
-- verificada. users não tem RLS.
-- name: DeleteUserAccount :execrows
DELETE FROM users WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(password_hash);
