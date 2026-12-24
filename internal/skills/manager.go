// Package skills manages reusable SKILL.md workflows, distillation, import, and personas.
package skills

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/llm"
	"github.com/IlucielI/computer-voice-agent/internal/memory"
)

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Skill represents a parsed SKILL.md workflow definition on disk.
type Skill struct {
	Slug        string
	Name        string
	Description string
	Body        string
	Raw         string
	Path        string
}

// Manager loads, saves, distills, and imports SKILL.md packs and indexes them into memory.Store.
type Manager struct {
	skillsDir string
	llm       llm.Client
	memory    memory.Store
}

// NewManager creates a Manager rooted at skillsDir (defaulting to constants.DefaultSkillsDir).
// llmClient and memStore are optional and may be nil when only local file operations are needed.
func NewManager(skillsDir string, llmClient llm.Client, memStore memory.Store) *Manager {
	resolved := strings.TrimSpace(skillsDir)
	if resolved == "" {
		resolved = constants.DefaultSkillsDir
	}
	return &Manager{
		skillsDir: expandHomePath(resolved),
		llm:       llmClient,
		memory:    memStore,
	}
}

// SkillsDir returns the resolved local directory where skills are stored.
func (m *Manager) SkillsDir() string {
	return m.skillsDir
}

// PersonaPrompt returns concise behavioral guidance for the configured agent persona.
func PersonaPrompt(persona string) string {
	switch strings.ToLower(strings.TrimSpace(persona)) {
	case constants.PersonaCoding:
		return "Persona (coding): Prioritize precise technical execution, shell/git/editor verification, and concise developer-focused status updates."
	case constants.PersonaWork:
		return "Persona (work): Prioritize structured productivity, calendar/email/browser accuracy, and clear executive summaries."
	case constants.PersonaCasual:
		return "Persona (casual): Use a warm, conversational tone with brief, friendly spoken responses."
	default:
		return ""
	}
}

// SaveSkill validates slug, persists SKILL.md under <skillsDir>/<slug>/SKILL.md,
// and indexes the skill into memory.Store when configured.
func (m *Manager) SaveSkill(ctx context.Context, slug, content string) (Skill, error) {
	if err := ctx.Err(); err != nil {
		return Skill{}, err
	}
	cleanSlug := Slugify(slug)
	if cleanSlug == "" {
		return Skill{}, fmt.Errorf("invalid empty skill slug %q", slug)
	}

	parsed, err := ParseSkill(cleanSlug, content)
	if err != nil {
		return Skill{}, err
	}

	skillDir := filepath.Join(m.skillsDir, cleanSlug)
	if err := os.MkdirAll(skillDir, 0o750); err != nil {
		return Skill{}, fmt.Errorf("create skill directory %s: %w", skillDir, err)
	}

	targetPath := filepath.Join(skillDir, constants.SkillFileName)
	if err := os.WriteFile(targetPath, []byte(parsed.Raw), 0o600); err != nil {
		return Skill{}, fmt.Errorf("write %s: %w", targetPath, err)
	}
	parsed.Path = targetPath

	if m.memory != nil {
		tag := constants.SkillMemoryTagPrefix + cleanSlug
		if err := m.memory.SaveEpisodic(ctx, formatSkillMemorySummary(parsed), []string{tag}); err != nil {
			return Skill{}, fmt.Errorf("index skill %s in memory: %w", cleanSlug, err)
		}
	}

	return parsed, nil
}

// Get loads a single skill by slug from <skillsDir>/<slug>/SKILL.md.
func (m *Manager) Get(slug string) (Skill, error) {
	cleanSlug := Slugify(slug)
	if cleanSlug == "" {
		return Skill{}, fmt.Errorf("invalid empty skill slug %q", slug)
	}

	skillPath := filepath.Join(m.skillsDir, cleanSlug, constants.SkillFileName)
	data, err := os.ReadFile(skillPath) // #nosec G304 -- path is scoped under skillsDir and sanitized slug
	if err != nil {
		return Skill{}, fmt.Errorf("read skill %s: %w", cleanSlug, err)
	}

	parsed, err := ParseSkill(cleanSlug, string(data))
	if err != nil {
		return Skill{}, err
	}
	parsed.Path = skillPath
	return parsed, nil
}

// LoadAll reads all installed skills from m.skillsDir sorted by slug.
func (m *Manager) LoadAll() ([]Skill, error) {
	entries, err := os.ReadDir(m.skillsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read skills dir %s: %w", m.skillsDir, err)
	}

	var result []Skill
	for _, entry := range entries {
		if !entry.IsDir() || Slugify(entry.Name()) == "" {
			continue
		}
		skill, loadErr := m.Get(entry.Name())
		if loadErr != nil {
			if errors.Is(loadErr, os.ErrNotExist) {
				continue
			}
			return nil, loadErr
		}
		result = append(result, skill)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Slug < result[j].Slug
	})
	return result, nil
}

// AddFromSource imports one or more SKILL.md files from a local file/directory or git repository URL.
func (m *Manager) AddFromSource(ctx context.Context, source string) ([]Skill, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return nil, fmt.Errorf("empty skill source")
	}
	if strings.HasPrefix(trimmed, "-") {
		return nil, fmt.Errorf("invalid skill source %q: must not start with '-'", trimmed)
	}

	if isGitSource(trimmed) {
		return m.addFromGit(ctx, trimmed)
	}

	resolved := expandHomePath(trimmed)
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("stat skill source %s: %w", resolved, err)
	}
	if !info.IsDir() {
		skill, importErr := m.importLocalFile(ctx, resolved)
		if importErr != nil {
			return nil, importErr
		}
		return []Skill{skill}, nil
	}
	return m.importLocalDir(ctx, resolved)
}

func (m *Manager) addFromGit(ctx context.Context, repoURL string) ([]Skill, error) {
	tmpDir, err := os.MkdirTemp("", "cva-skill-import-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir for git clone: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	cloneCtx, cancel := context.WithTimeout(ctx, time.Duration(constants.DefaultSkillAddTimeoutSeconds)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cloneCtx, "git", "clone", "--depth", "1", "--", repoURL, tmpDir) // #nosec G204 -- explicit git clone of user-requested skill repository
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git clone %s: %w (%s)", repoURL, err, strings.TrimSpace(string(out)))
	}
	return m.importLocalDir(ctx, tmpDir)
}

func (m *Manager) importLocalFile(ctx context.Context, filePath string) (Skill, error) {
	info, err := os.Lstat(filePath)
	if err != nil {
		return Skill{}, fmt.Errorf("stat skill file %s: %w", filePath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Skill{}, fmt.Errorf("refusing symlink skill file %s", filePath)
	}
	data, err := os.ReadFile(filePath) // #nosec G304 -- user-provided local skill file path
	if err != nil {
		return Skill{}, fmt.Errorf("read skill file %s: %w", filePath, err)
	}
	content := string(data)
	slug := deriveSlugFromFile(filePath, content)
	return m.SaveSkill(ctx, slug, content)
}

func (m *Manager) importLocalDir(ctx context.Context, dirPath string) ([]Skill, error) {
	var skillFiles []string
	err := filepath.WalkDir(dirPath, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && d.Name() == constants.SkillFileName {
			skillFiles = append(skillFiles, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan skill directory %s: %w", dirPath, err)
	}
	if len(skillFiles) == 0 {
		return nil, fmt.Errorf("no %s files found in %s", constants.SkillFileName, dirPath)
	}

	sort.Strings(skillFiles)
	imported := make([]Skill, 0, len(skillFiles))
	for _, filePath := range skillFiles {
		skill, importErr := m.importLocalFile(ctx, filePath)
		if importErr != nil {
			return nil, importErr
		}
		imported = append(imported, skill)
	}
	return imported, nil
}

// ParseSkill parses YAML frontmatter (name, description) and Markdown body from a SKILL.md document.
func ParseSkill(slug, content string) (Skill, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	trimmed := strings.TrimSpace(normalized)
	if trimmed == "" {
		return Skill{}, fmt.Errorf("empty skill content")
	}

	fm, body, err := splitFrontmatter(trimmed)
	if err != nil {
		return Skill{}, err
	}

	name := strings.TrimSpace(fm.Name)
	if name == "" {
		name = slug
	}

	return Skill{
		Slug:        slug,
		Name:        name,
		Description: strings.TrimSpace(fm.Description),
		Body:        strings.TrimSpace(body),
		Raw:         trimmed + "\n",
	}, nil
}

func splitFrontmatter(content string) (frontmatter, string, error) {
	if !strings.HasPrefix(content, "---\n") {
		return frontmatter{}, content, nil
	}

	rest := strings.TrimPrefix(content, "---\n")
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return frontmatter{}, "", fmt.Errorf("unterminated YAML frontmatter")
	}

	yamlBlock := rest[:idx]
	body := strings.TrimPrefix(rest[idx+len("\n---"):], "\n")

	var fm frontmatter
	if err := yaml.Unmarshal([]byte(yamlBlock), &fm); err != nil {
		return frontmatter{}, "", fmt.Errorf("parse YAML frontmatter: %w", err)
	}
	return fm, body, nil
}

// Slugify normalizes an arbitrary skill name or title into a safe directory slug.
func Slugify(input string) string {
	var b strings.Builder
	lastHyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(input)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastHyphen = false
			continue
		}
		if !lastHyphen && b.Len() > 0 {
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func deriveSlugFromFile(filePath, content string) string {
	if parsed, err := ParseSkill("", content); err == nil {
		if slug := Slugify(parsed.Name); slug != "" {
			return slug
		}
	}
	base := filepath.Base(filePath)
	if base == constants.SkillFileName {
		if slug := Slugify(filepath.Base(filepath.Dir(filePath))); slug != "" {
			return slug
		}
	}
	ext := filepath.Ext(base)
	return Slugify(strings.TrimSuffix(base, ext))
}

func isGitSource(source string) bool {
	if strings.HasPrefix(source, "-") {
		return false
	}
	lower := strings.ToLower(source)
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "ssh://") ||
		strings.HasPrefix(lower, "git@") ||
		strings.HasSuffix(lower, ".git")
}

func formatSkillMemorySummary(skill Skill) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Skill: %s", skill.Name)
	if skill.Description != "" {
		fmt.Fprintf(&b, "\nDescription: %s", skill.Description)
	}
	if skill.Body != "" {
		fmt.Fprintf(&b, "\n\n%s", skill.Body)
	}
	return strings.TrimSpace(b.String())
}

func expandHomePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return trimmed
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return trimmed
		}
		if trimmed == "~" {
			return home
		}
		return filepath.Join(home, trimmed[2:])
	}
	return trimmed
}
