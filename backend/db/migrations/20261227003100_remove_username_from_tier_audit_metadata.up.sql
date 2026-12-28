-- audit_logs.metadata has no foreign key, so a username copied into it outlives
-- the account it belongs to. The tier change rows are the ones that carried
-- one; entity_id already says which account they are about.
UPDATE audit_logs
   SET metadata = metadata - 'username'
 WHERE entity_type = 'user'
   AND action IN ('tier_promotion', 'tier_demotion')
   AND metadata->>'username' IS NOT NULL;
