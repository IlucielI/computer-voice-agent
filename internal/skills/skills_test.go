package skills_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
	"github.com/IlucielI/computer-voice-agent/internal/skills"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
)

type stubLLM struct {
	response string
	calls    int
	lastUser string
}

func (s *stubLLM) Plan(_ context.Context, _, userPrompt string, _ []byte) (string, error) {
	s.calls++
	s.lastUser = userPrompt
	return s.response, nil
}

func (s *stubLLM) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	return "", nil
}

func (s *stubLLM) Speak(_ context.Context, _, _, _ string) ([]byte, error) {
	return nil, nil
}

type stubMemoryStore struct {
	saved []savedMemory
}

type savedMemory struct {
	summary string
	tags    []string
}

func (m *stubMemoryStore) SaveEpisodic(_ context.Context, summary string, tags []string) error {
	m.saved = append(m.saved, savedMemory{summary: summary, tags: tags})
	return nil
}

func (m *stubMemoryStore) Search(_ context.Context, _ string, _ int, _ float64) ([]memory.EpisodicMemory, error) {
	return nil, nil
}

func (m *stubMemoryStore) Clear(_ context.Context) error { return nil }
func (m *stubMemoryStore) Close() error                  { return nil }

func TestSaveParseAndLoadAll(t *testing.T) {
	dir := t.TempDir()
	mem := &stubMemoryStore{}
	mgr := skills.NewManager(dir, nil, mem)

	raw := "---\nname: Deploy Staging\ndescription: Deploy current branch to staging server\n---\n\n# Deploy Staging\n\n1. Run tests\n2. Push tag\n"
	saved, err := mgr.SaveSkill(context.Background(), "Deploy Staging!", raw)
	if err != nil {
		t.Fatalf("SaveSkill failed: %v", err)
	}
	if saved.Slug != "deploy-staging" {
		t.Fatalf("expected slug deploy-staging, got %q", saved.Slug)
	}
	if saved.Name != "Deploy Staging" {
		t.Fatalf("expected name Deploy Staging, got %q", saved.Name)
	}
	if saved.Description != "Deploy current branch to staging server" {
		t.Fatalf("unexpected description: %q", saved.Description)
	}
	if !strings.Contains(saved.Body, "1. Run tests") {
		t.Fatalf("expected markdown body, got %q", saved.Body)
	}

	if len(mem.saved) != 1 {
		t.Fatalf("expected 1 memory entry, got %d", len(mem.saved))
	}
	wantTag := constants.SkillMemoryTagPrefix + "deploy-staging"
	if len(mem.saved[0].tags) != 1 || mem.saved[0].tags[0] != wantTag {
		t.Fatalf("expected tag %q, got %v", wantTag, mem.saved[0].tags)
	}

	loaded, err := mgr.Get("deploy-staging")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if loaded.Name != saved.Name || loaded.Description != saved.Description {
		t.Fatalf("loaded skill mismatch: %+v", loaded)
	}

	all, err := mgr.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	if len(all) != 1 || all[0].Slug != "deploy-staging" {
		t.Fatalf("unexpected LoadAll result: %+v", all)
	}
}

func TestAutoDistill_ThresholdAndErrorRecovery(t *testing.T) {
	dir := t.TempDir()
	mem := &stubMemoryStore{}
	llmClient := &stubLLM{
		response: "```markdown\n---\nname: Fix Lint Errors\ndescription: Run linter and fix reported Go issues\n---\n\n1. Run make lint\n2. Fix errors\n```",
	}
	mgr := skills.NewManager(dir, llmClient, mem)

	// Case 1: Fewer than 4 steps and no error recovery -> should NOT distill.
	shortHistory := []templates.HistoryStep{
		{Step: 1, Action: "shell", Observation: "ok"},
		{Step: 2, Action: "respond", Status: "Done"},
	}
	_, distilled, err := mgr.AutoDistill(context.Background(), "quick check", shortHistory)
	if err != nil {
		t.Fatalf("AutoDistill short history error: %v", err)
	}
	if distilled {
		t.Fatal("expected AutoDistill to skip when < 4 steps and no error recovery")
	}
	if llmClient.calls != 0 {
		t.Fatalf("expected 0 LLM calls, got %d", llmClient.calls)
	}

	// Case 2: >= 4 steps -> should distill and index into memory.Store.
	longHistory := []templates.HistoryStep{
		{Step: 1, Action: "shell", Observation: "step 1"},
		{Step: 2, Action: "shell", Observation: "step 2"},
		{Step: 3, Action: "shell", Observation: "step 3"},
		{Step: 4, Action: "done", Status: "Completed"},
	}
	skill, distilled, err := mgr.AutoDistill(context.Background(), "fix lint", longHistory)
	if err != nil {
		t.Fatalf("AutoDistill long history error: %v", err)
	}
	if !distilled {
		t.Fatal("expected AutoDistill to trigger at >= 4 steps")
	}
	if skill.Slug != "fix-lint-errors" {
		t.Fatalf("expected slug fix-lint-errors, got %q", skill.Slug)
	}
	if len(mem.saved) != 1 || mem.saved[0].tags[0] != "skill:fix-lint-errors" {
		t.Fatalf("expected skill indexed in memory, got %+v", mem.saved)
	}

	// Case 3: < 4 steps BUT recovered from an error -> should distill.
	llmClient.response = "---\nname: Recover Build\ndescription: Retry build after clearing cache\n---\n\n1. Clean cache\n2. Rebuild\n"
	recoveredHistory := []templates.HistoryStep{
		{Step: 1, Action: "shell", Error: "build failed: stale cache"},
		{Step: 2, Action: "shell", Observation: "cache cleaned and build succeeded"},
	}
	recSkill, distilled, err := mgr.AutoDistill(context.Background(), "rebuild project", recoveredHistory)
	if err != nil {
		t.Fatalf("AutoDistill error recovery failed: %v", err)
	}
	if !distilled {
		t.Fatal("expected AutoDistill to trigger on error recovery")
	}
	if recSkill.Slug != "recover-build" {
		t.Fatalf("expected slug recover-build, got %q", recSkill.Slug)
	}
	if len(mem.saved) != 2 {
		t.Fatalf("expected 2 indexed skills in memory, got %d", len(mem.saved))
	}
}

func TestAddFromSource_LocalFileAndDirectory(t *testing.T) {
	srcRoot := t.TempDir()
	packDir := filepath.Join(srcRoot, "pack", "check-pr")
	if err := os.MkdirAll(packDir, 0o750); err != nil {
		t.Fatal(err)
	}
	skillContent := "---\nname: Check PR\ndescription: Inspect open pull requests\n---\n\n1. Run gh pr list\n"
	skillFile := filepath.Join(packDir, constants.SkillFileName)
	if err := os.WriteFile(skillFile, []byte(skillContent), 0o600); err != nil {
		t.Fatal(err)
	}

	destDir := t.TempDir()
	mem := &stubMemoryStore{}
	mgr := skills.NewManager(destDir, nil, mem)

	imported, err := mgr.AddFromSource(context.Background(), filepath.Join(srcRoot, "pack"))
	if err != nil {
		t.Fatalf("AddFromSource dir failed: %v", err)
	}
	if len(imported) != 1 || imported[0].Slug != "check-pr" {
		t.Fatalf("unexpected imported skills: %+v", imported)
	}
	if _, err := os.Stat(filepath.Join(destDir, "check-pr", constants.SkillFileName)); err != nil {
		t.Fatalf("expected copied SKILL.md on disk: %v", err)
	}
	if len(mem.saved) != 1 || mem.saved[0].tags[0] != "skill:check-pr" {
		t.Fatalf("expected imported skill indexed in memory, got %+v", mem.saved)
	}
}

func TestPersonaPrompt(t *testing.T) {
	for _, persona := range []string{constants.PersonaCoding, constants.PersonaWork, constants.PersonaCasual} {
		if got := skills.PersonaPrompt(persona); got == "" {
			t.Errorf("expected non-empty persona prompt for %q", persona)
		}
	}
	if got := skills.PersonaPrompt("unknown"); got != "" {
		t.Errorf("expected empty prompt for unknown persona, got %q", got)
	}
}

func TestAddFromSource_RejectsFlagInjectionAndSymlink(t *testing.T) {
	mgr := skills.NewManager(t.TempDir(), nil, nil)

	if _, err := mgr.AddFromSource(context.Background(), "--upload-pack=evil.git"); err == nil {
		t.Fatal("expected AddFromSource to reject leading dash git flag injection")
	}

	srcDir := t.TempDir()
	target := filepath.Join(srcDir, "real.md")
	if err := os.WriteFile(target, []byte("---\nname: real\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(srcDir, "link.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	if _, err := mgr.AddFromSource(context.Background(), link); err == nil {
		t.Fatal("expected AddFromSource to reject symlink file")
	}
}
