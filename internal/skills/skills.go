// Copyright 2026 Thiago Gonzaga
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package skills discovers SKILL.md runbook files from configured and default
// directories and exposes them through the read_skill agent tool.
package skills

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	skillFileName = "SKILL.md"
	maxSkillBytes = 64 * 1024
	maxDescBytes  = 240
)

var validSkillNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// Skill describes one discovered SKILL.md runbook.
type Skill struct {
	Name        string
	Description string
	Path        string
	Body        string
}

type frontMatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Catalog holds discovered skills indexed by validated name.
type Catalog struct {
	ordered []Skill
	byName  map[string]Skill
}

// DefaultDirs returns the auto-discovered skill directories: project-local
// .opsllama/skills followed by user-level ~/.config/opsllama/skills (when $HOME
// can be resolved).
func DefaultDirs() []string {
	dirs := []string{filepath.Join(".opsllama", "skills")}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".config", "opsllama", "skills"))
	}
	return dirs
}

// ParseDirs splits a comma-separated skills-dir flag/env string into cleaned
// directory paths, preserving order and dropping empty elements.
func ParseDirs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// Discover scans dirs in order for <dir>/<entry>/SKILL.md files. Missing
// directories are skipped cleanly. Earlier directories win when two skills
// resolve to the same name.
func Discover(dirs []string) (*Catalog, error) {
	cat := &Catalog{byName: make(map[string]Skill)}
	seenDirs := make(map[string]struct{}, len(dirs))

	for _, dir := range dirs {
		cleanDir := filepath.Clean(dir)
		if cleanDir == "" || cleanDir == "." {
			continue
		}
		if _, seen := seenDirs[cleanDir]; seen {
			continue
		}
		seenDirs[cleanDir] = struct{}{}

		if err := scanSkillRoot(cleanDir, cat); err != nil {
			return nil, err
		}
	}
	sort.Slice(cat.ordered, func(i, j int) bool {
		return cat.ordered[i].Name < cat.ordered[j].Name
	})
	return cat, nil
}

func isDirOrSymlinkDir(entry os.DirEntry, path string) bool {
	if entry.IsDir() {
		return true
	}
	if entry.Type()&os.ModeSymlink == 0 {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func scanSkillRoot(rootDir string, cat *Catalog) error {
	resolvedRoot, err := filepath.EvalSymlinks(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolve skills dir %s: %w", rootDir, err)
	}
	entries, err := os.ReadDir(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read skills dir %s: %w", rootDir, err)
	}
	for _, entry := range entries {
		// Skip dot-prefixed entries such as Kubernetes ConfigMap ..data / ..2026_* mirrors.
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		skillDir := filepath.Join(rootDir, entry.Name())
		if !isDirOrSymlinkDir(entry, skillDir) {
			continue
		}
		resolvedDir, err := filepath.EvalSymlinks(skillDir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(resolvedRoot, resolvedDir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("skill dir %s resolves outside %s", skillDir, rootDir)
		}
		skillPath := filepath.Join(skillDir, skillFileName)
		skill, ok, err := loadOneSkill(skillDir, skillPath, entry.Name())
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, exists := cat.byName[skill.Name]; exists {
			continue
		}
		cat.byName[skill.Name] = skill
		cat.ordered = append(cat.ordered, skill)
	}
	return nil
}

func loadOneSkill(skillDir, skillPath, fallbackName string) (Skill, bool, error) {
	resolvedDir, err := filepath.EvalSymlinks(skillDir)
	if err != nil {
		return Skill{}, false, nil
	}
	resolvedFile, err := filepath.EvalSymlinks(skillPath)
	if errors.Is(err, os.ErrNotExist) {
		return Skill{}, false, nil
	}
	if err != nil {
		return Skill{}, false, fmt.Errorf("resolve skill %s: %w", skillPath, err)
	}
	rel, err := filepath.Rel(resolvedDir, resolvedFile)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return Skill{}, false, fmt.Errorf("skill %s resolves outside %s", skillPath, skillDir)
	}

	f, err := os.Open(resolvedFile) //nolint:gosec // G304: path is resolved and verified inside skillDir
	if errors.Is(err, os.ErrNotExist) {
		return Skill{}, false, nil
	}
	if err != nil {
		return Skill{}, false, fmt.Errorf("open skill %s: %w", skillPath, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxSkillBytes+1))
	if err != nil {
		return Skill{}, false, fmt.Errorf("read skill %s: %w", skillPath, err)
	}
	if len(data) > maxSkillBytes {
		return Skill{}, false, fmt.Errorf("skill %s exceeds %d byte limit", skillPath, maxSkillBytes)
	}

	fm, body, err := parseSkillMarkdown(skillPath, data)
	if err != nil {
		return Skill{}, false, err
	}
	name := strings.TrimSpace(fm.Name)
	if name == "" {
		name = fallbackName
	}
	if !validSkillNameRE.MatchString(name) {
		return Skill{}, false, fmt.Errorf("invalid skill name %q in %s", name, skillPath)
	}
	desc := strings.TrimSpace(fm.Description)
	if desc == "" {
		desc = firstNonEmptyLine(body)
	}
	if len(desc) > maxDescBytes {
		desc = desc[:maxDescBytes-3] + "..."
	}

	return Skill{
		Name:        name,
		Description: desc,
		Path:        skillPath,
		Body:        body,
	}, true, nil
}

func parseSkillMarkdown(path string, data []byte) (frontMatter, string, error) {
	text := string(data)
	firstNL := strings.Index(text, "\n")
	if firstNL < 0 || strings.TrimRight(text[:firstNL], " \t\r") != "---" {
		return frontMatter{}, strings.TrimSpace(text), nil
	}

	rest := text[firstNL+1:]
	closeIdx := findClosingDelimiter(rest)
	if closeIdx < 0 {
		return frontMatter{}, strings.TrimSpace(text), nil
	}

	var fm frontMatter
	if err := yaml.Unmarshal([]byte(rest[:closeIdx]), &fm); err != nil {
		return frontMatter{}, "", fmt.Errorf("parse front-matter in %s: %w", path, err)
	}
	var body string
	afterClose := rest[closeIdx:]
	if nl := strings.Index(afterClose, "\n"); nl >= 0 {
		body = strings.TrimSpace(afterClose[nl+1:])
	}
	return fm, body, nil
}

func findClosingDelimiter(s string) int {
	offset := 0
	for offset <= len(s) {
		nl := strings.Index(s[offset:], "\n")
		var line string
		if nl < 0 {
			line = s[offset:]
		} else {
			line = s[offset : offset+nl]
		}
		if strings.TrimRight(line, " \t\r") == "---" {
			return offset
		}
		if nl < 0 {
			break
		}
		offset += nl + 1
	}
	return -1
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(strings.TrimLeft(line, "# "))
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// Len returns the number of discovered skills in the catalog.
func (c *Catalog) Len() int {
	if c == nil {
		return 0
	}
	return len(c.ordered)
}

// Get looks up a skill by exact name.
func (c *Catalog) Get(name string) (Skill, bool) {
	if c == nil {
		return Skill{}, false
	}
	s, ok := c.byName[name]
	return s, ok
}

// PromptIndex formats a compact Markdown index of available skills for the
// system prompt, or returns "" if the catalog is empty.
func (c *Catalog) PromptIndex() string {
	if c == nil || len(c.ordered) == 0 {
		return ""
	}
	var b strings.Builder
	for i, s := range c.ordered {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- **")
		b.WriteString(s.Name)
		b.WriteString("**")
		if s.Description != "" {
			b.WriteString(": ")
			b.WriteString(s.Description)
		}
	}
	return b.String()
}

// PromptSection formats the Available Skills system-prompt appendix for this
// catalog, or returns "" when the catalog is empty.
func (c *Catalog) PromptSection() string {
	idx := c.PromptIndex()
	if idx == "" {
		return ""
	}
	return "\n\n## Available Skills (Mandatory Turn-1 Runbook Lookup)\n\n" +
		"On your FIRST turn (in parallel with target_preflight, BEFORE calling generic k8s_* tools), " +
		"check whether any skill below matches the user's incident. If one matches, you MUST call " +
		"`read_skill` with its exact name and follow its runbook steps:\n\n" + idx
}
