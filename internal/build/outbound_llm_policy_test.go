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

package build_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// forbiddenExternalLLMSDKs enforces the outbound LLM policy from issue #30:
// opsllama must talk directly to an operator-configured Ollama endpoint and
// never bundle third-party commercial LLM SDKs.
var forbiddenExternalLLMSDKs = []string{
	"openai",
	"anthropic",
	"cohere",
	"mistral",
}

// TestGoMod_NoExternalLLMSDKs ensures no external commercial LLM SDK module is
// added to go.mod's direct or indirect requirements.
func TestGoMod_NoExternalLLMSDKs(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	require.NoError(t, err)

	for i, line := range strings.Split(string(raw), "\n") {
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		trimmed := strings.TrimSpace(strings.ToLower(line))
		if trimmed == "" || strings.HasPrefix(trimmed, "module ") {
			continue
		}
		for _, sdk := range forbiddenExternalLLMSDKs {
			require.NotContainsf(t, trimmed, sdk,
				"go.mod line %d references forbidden external LLM SDK %q", i+1, sdk)
		}
	}
}
