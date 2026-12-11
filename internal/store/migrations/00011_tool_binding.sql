-- +goose Up
-- Which concrete tool a project uses for a tool class (agent, editor, ...).
-- Shapes are keyed by class, so one shape serves claude in one project and
-- codex in another; bake resolves the class slot from this table.
CREATE TABLE tool_binding (
  root TEXT NOT NULL,
  class TEXT NOT NULL,
  tool TEXT NOT NULL,
  hits INTEGER NOT NULL DEFAULT 0,
  last_seen INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (root, class, tool)
) WITHOUT ROWID;
CREATE INDEX idx_tool_binding_class_seen ON tool_binding (class, last_seen);
