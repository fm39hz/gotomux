package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"github.com/fm39hz/gotomux/internal/store/dbgen"
)

// ToolBindingRepository resolves a tool class (agent, editor, files, git) to
// the concrete tool a project uses. It is optional on Storer so test doubles
// that do not learn tools keep working; callers type-assert it.
type ToolBindingRepository interface {
	// RecordToolUse counts one start of tool in the project at root.
	RecordToolUse(root, class, tool string, at int64) error
	// PreferredTool is the project's tool for class, else the tool of that
	// class used most recently anywhere. ok=false when nothing was learned.
	PreferredTool(root, class string) (tool string, ok bool)
}

var _ ToolBindingRepository = (*Store)(nil)

func (s *Store) RecordToolUse(root, class, tool string, at int64) error {
	root, class, tool = cleanRoot(root), strings.TrimSpace(class), strings.TrimSpace(tool)
	if root == "" || class == "" || tool == "" || at <= 0 {
		return nil
	}
	return s.q.RecordToolUse(storeContext, dbgen.RecordToolUseParams{Root: root, Class: class, Tool: tool, LastSeen: at})
}

func (s *Store) PreferredTool(root, class string) (string, bool) {
	root, class = cleanRoot(root), strings.TrimSpace(class)
	if class == "" {
		return "", false
	}
	if root != "" {
		tool, err := s.q.ProjectToolForClass(storeContext, dbgen.ProjectToolForClassParams{Root: root, Class: class})
		if err == nil && tool != "" {
			return tool, true
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", false
		}
	}
	tool, err := s.q.LatestToolForClass(storeContext, class)
	if err != nil || tool == "" {
		return "", false
	}
	return tool, true
}

func cleanRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	return filepath.Clean(root)
}
