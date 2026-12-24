-- Reverses the visitor action totals, which are lost. A binary that still
-- counts keeps working: a failed count is logged and nothing else.
DROP TABLE IF EXISTS visitor_action_counts;
