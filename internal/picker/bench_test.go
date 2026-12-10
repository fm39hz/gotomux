package picker

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func seedBenchGitRepo(b *testing.B, repo, branch string) {
	b.Helper()
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		b.Fatal(err)
	}
	head := fmt.Sprintf("ref: refs/heads/%s\n", branch)
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(head), 0o644); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkEnrichAllCold(b *testing.B) {
	dir := b.TempDir()
	for i := range 20 {
		repo := filepath.Join(dir, fmt.Sprintf("repo-%d", i))
		seedBenchGitRepo(b, repo, "develop")
	}
	zoxSrc := &zoxideSource{}
	bySrc := map[Source][]Item{zoxSrc: {}}
	for i := range 20 {
		repo := filepath.Join(dir, fmt.Sprintf("repo-%d", i))
		bySrc[zoxSrc] = append(bySrc[zoxSrc], Item{Path: repo})
	}

	b.ResetTimer()
	b.Run("parallel", func(b *testing.B) {
		gitBranchCache = sync.Map{}
		for range b.N {
			enrichAllSync(bySrc)
		}
	})
	b.Run("sequential", func(b *testing.B) {
		gitBranchCache = sync.Map{}
		for range b.N {
			for _, it := range bySrc[zoxSrc] {
				_ = readGitBranch(it.Path)
			}
		}
	})
}

func BenchmarkEnrichAllWarm(b *testing.B) {
	dir := b.TempDir()
	for i := range 20 {
		repo := filepath.Join(dir, fmt.Sprintf("repo-%d", i))
		seedBenchGitRepo(b, repo, "main")
	}
	zoxSrc := &zoxideSource{}
	bySrc := map[Source][]Item{zoxSrc: {}}
	for i := range 20 {
		repo := filepath.Join(dir, fmt.Sprintf("repo-%d", i))
		bySrc[zoxSrc] = append(bySrc[zoxSrc], Item{Path: repo})
	}
	enrichAllSync(bySrc)

	b.ResetTimer()
	b.Run("setGitBranch", func(b *testing.B) {
		for range b.N {
			view := make([]Item, len(bySrc[zoxSrc]))
			copy(view, bySrc[zoxSrc])
			for i := range view {
				setGitBranch(&view[i])
			}
		}
	})
}
