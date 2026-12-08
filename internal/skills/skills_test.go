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

package skills_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/devops-thiago/opsllama/internal/skills"
	"github.com/devops-thiago/opsllama/internal/tools"
)

func writeSkillFile(t *testing.T, root, dirName, content string) {
	t.Helper()
	dir := filepath.Join(root, dirName)
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o600))
}

func TestDiscover_FrontMatterPrecedenceAndDefaults(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	writeSkillFile(t, first, "crashloop-triage", "---\nname: crashloop-triage\ndescription: Triage CrashLoopBackOff pods\n---\nCheck logs first.")
	writeSkillFile(t, second, "crashloop-triage", "---\nname: crashloop-triage\ndescription: Overridden duplicate\n---\nOlder copy.")
	writeSkillFile(t, second, "oom-runbook", "# Handle OOMKilled containers\nIncrease memory limit.")

	cat, err := skills.Discover([]string{missing, first, second})
	require.NoError(t, err)
	require.Equal(t, 2, cat.Len())

	s1, ok := cat.Get("crashloop-triage")
	require.True(t, ok)
	require.Equal(t, "Triage CrashLoopBackOff pods", s1.Description)
	require.Equal(t, "Check logs first.", s1.Body)

	s2, ok := cat.Get("oom-runbook")
	require.True(t, ok)
	require.Equal(t, "Handle OOMKilled containers", s2.Description)

	idx := cat.PromptIndex()
	require.Contains(t, idx, "- **crashloop-triage**: Triage CrashLoopBackOff pods")
	require.Contains(t, idx, "- **oom-runbook**: Handle OOMKilled containers")
}

func TestDiscover_ErrorsOnSizeAndInvalidNameAndSymlinkEscape(t *testing.T) {
	t.Run("exceeds size limit", func(t *testing.T) {
		dir := t.TempDir()
		writeSkillFile(t, dir, "huge-skill", strings.Repeat("x", 65*1024))
		_, err := skills.Discover([]string{dir})
		require.ErrorContains(t, err, "exceeds")
	})

	t.Run("invalid name", func(t *testing.T) {
		dir := t.TempDir()
		writeSkillFile(t, dir, "Bad_Name", "body")
		_, err := skills.Discover([]string{dir})
		require.ErrorContains(t, err, "invalid skill name")
	})

	t.Run("symlink escaping skill dir rejected", func(t *testing.T) {
		root := t.TempDir()
		outside := filepath.Join(t.TempDir(), "secret.md")
		require.NoError(t, os.WriteFile(outside, []byte("secret"), 0o600))
		skillDir := filepath.Join(root, "escape-skill")
		require.NoError(t, os.MkdirAll(skillDir, 0o750))
		require.NoError(t, os.Symlink(outside, filepath.Join(skillDir, "SKILL.md")))

		_, err := skills.Discover([]string{root})
		require.ErrorContains(t, err, "resolves outside")
	})
}

func TestReadSkillTool(t *testing.T) {
	dir := t.TempDir()
	writeSkillFile(t, dir, "dns-debug", "---\ndescription: Debug CoreDNS outages\n---\nVerify kube-dns pods.")

	cat, err := skills.Discover([]string{dir})
	require.NoError(t, err)

	tool := skills.NewReadSkillTool(cat)
	require.Equal(t, "read_skill", tool.Name())
	require.Equal(t, tools.OutputHintCategoryTruncated, tool.MaxOutputHint())
	require.NotEmpty(t, tool.Description())
	require.True(t, json.Valid(tool.Schema()))

	_, failEnv := tool.Validate([]byte(`{"name":"../bad"}`))
	require.NotNil(t, failEnv)
	require.Equal(t, tools.OutcomeInvalidArgs, failEnv.Outcome)

	args, failEnv := tool.Validate([]byte(`{"name":"dns-debug"}`))
	require.Nil(t, failEnv)
	env, err := tool.Execute(context.Background(), args, tools.Deps{
		Limits: tools.Limits{MaxToolBytes: 32 * 1024},
	})
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeOK, env.Outcome)
	require.Contains(t, string(env.Data), "Verify kube-dns pods.")

	missingArgs, failEnv := tool.Validate([]byte(`{"name":"unknown-skill"}`))
	require.Nil(t, failEnv)
	missingEnv, err := tool.Execute(context.Background(), missingArgs, tools.Deps{})
	require.NoError(t, err)
	require.Equal(t, tools.OutcomeNotFound, missingEnv.Outcome)
}

func TestDiscover_KubernetesConfigMapSymlinkLayout(t *testing.T) {
	t.Run("discovers symlinked skill dirs under ..data and ignores dot dirs", func(t *testing.T) {
		root := t.TempDir()
		snapshotDir := filepath.Join(root, "..2026_12_04_11_00_00")
		writeSkillFile(t, snapshotDir, "service-triage", "---\nname: service-triage\ndescription: Standard outage triage checklist\n---\nCheck endpoints first.")

		require.NoError(t, os.Symlink("..2026_12_04_11_00_00", filepath.Join(root, "..data")))
		require.NoError(t, os.Symlink(filepath.Join("..data", "service-triage"), filepath.Join(root, "service-triage")))

		cat, err := skills.Discover([]string{root})
		require.NoError(t, err)
		require.Equal(t, 1, cat.Len())

		s, ok := cat.Get("service-triage")
		require.True(t, ok)
		require.Equal(t, "Standard outage triage checklist", s.Description)
		require.Equal(t, "Check endpoints first.", s.Body)
	})

	t.Run("rejects symlinked skill dir escaping skills root", func(t *testing.T) {
		root := t.TempDir()
		outsideRoot := t.TempDir()
		writeSkillFile(t, outsideRoot, "escaped", "secret instructions")

		require.NoError(t, os.Symlink(filepath.Join(outsideRoot, "escaped"), filepath.Join(root, "escaped")))

		_, err := skills.Discover([]string{root})
		require.ErrorContains(t, err, "resolves outside")
	})
}

func TestExamplesSkillsCatalog(t *testing.T) {
	cat, err := skills.Discover([]string{filepath.Join("..", "..", "examples", "skills")})
	require.NoError(t, err)

	expected := []string{
		"crashloop-oom-triage",
		"gpu-triage",
		"node-pressure-evictions",
		"pending-pod-scheduling",
		"rds-latency-saturation",
		"rollout-gitops-regression",
		"service-5xx-endpoints",
	}
	require.Equal(t, len(expected), cat.Len())

	section := cat.PromptSection()
	require.Contains(t, section, "## Available Skills")
	require.Contains(t, section, "read_skill")

	for _, name := range expected {
		s, ok := cat.Get(name)
		require.True(t, ok, "expected skill %q in examples/skills", name)
		require.NotEmpty(t, s.Description)
		require.NotEmpty(t, s.Body)
		require.Contains(t, section, "**"+name+"**")
	}
}
