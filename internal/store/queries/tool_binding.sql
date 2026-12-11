-- name: RecordToolUse :exec
INSERT INTO tool_binding (root, class, tool, hits, last_seen) VALUES (?, ?, ?, 1, ?)
ON CONFLICT (root, class, tool) DO UPDATE SET
  hits = hits + 1,
  last_seen = MAX(last_seen, excluded.last_seen);

-- Project choice: the tool used on the most recent day wins, then the one used
-- most often; the remaining keys only make ties resolve the same way every time.
-- name: ProjectToolForClass :one
SELECT tool FROM tool_binding
WHERE root = ? AND class = ?
ORDER BY last_seen / 86400 DESC, hits DESC, last_seen DESC, tool ASC
LIMIT 1;

-- name: LatestToolForClass :one
SELECT tool FROM tool_binding
WHERE class = ?
ORDER BY last_seen DESC, hits DESC, tool ASC, root ASC
LIMIT 1;

-- Never removes a row ProjectToolForClass or LatestToolForClass could still
-- return: only rows past the cutoff that a newer row of the same project and
-- class has superseded.
-- name: PruneToolBinding :exec
DELETE FROM tool_binding AS b
WHERE b.last_seen < ?
  AND EXISTS (
    SELECT 1 FROM tool_binding b2
    WHERE b2.root = b.root AND b2.class = b.class AND b2.last_seen > b.last_seen
  );
