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

package skills

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/devops-thiago/opsllama/internal/tools"
)

const schemaReadSkill = `{
	"type": "object",
	"additionalProperties": false,
	"properties": {
		"name": {
			"type": "string",
			"description": "Exact name of the skill from Available Skills (e.g. k8s-crashloop-runbook)"
		}
	},
	"required": ["name"]
}`

// ReadSkillArgs holds validated arguments for read_skill.
type ReadSkillArgs struct {
	Name string `json:"name"`
}

// ReadSkillTool implements tools.Tool for reading discovered SKILL.md runbooks.
type ReadSkillTool struct {
	catalog *Catalog
}

// NewReadSkillTool constructs a ReadSkillTool backed by catalog.
func NewReadSkillTool(catalog *Catalog) ReadSkillTool {
	return ReadSkillTool{catalog: catalog}
}

// Name returns the registered tool identifier.
func (ReadSkillTool) Name() string { return "read_skill" }

// MaxOutputHint declares that read_skill output is bounded by MaxToolBytes.
func (ReadSkillTool) MaxOutputHint() int { return tools.OutputHintCategoryTruncated }

// Description returns the concise model-facing tool description.
func (ReadSkillTool) Description() string {
	return "Load the full SKILL.md runbook instructions for a matching skill listed under Available Skills. ALWAYS call this on Turn 1 (alongside target_preflight) whenever the user's incident matches a listed skill."
}

// Schema returns the closed JSON schema for read_skill arguments.
func (ReadSkillTool) Schema() json.RawMessage { return json.RawMessage(schemaReadSkill) }

// Validate parses and validates raw JSON tool arguments.
func (ReadSkillTool) Validate(raw json.RawMessage) (any, *tools.Envelope) {
	if len(raw) == 0 {
		return nil, invalidArgs("missing JSON arguments")
	}
	var a ReadSkillArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, invalidArgs(fmt.Sprintf("invalid JSON arguments: %v", err))
	}
	if !validSkillNameRE.MatchString(a.Name) {
		return nil, invalidArgs("name must match ^[a-z0-9][a-z0-9._-]{0,63}$")
	}
	return a, nil
}

// Execute returns the scrubbed SKILL.md body for the requested skill.
func (t ReadSkillTool) Execute(_ context.Context, args any, deps tools.Deps) (tools.Envelope, error) {
	a := args.(ReadSkillArgs)
	s, ok := t.catalog.Get(a.Name)
	if !ok {
		return tools.Envelope{
			Outcome: tools.OutcomeNotFound,
			Summary: fmt.Sprintf("skill %q not found", a.Name),
			Error:   "skill not found",
		}, nil
	}

	payload := map[string]string{
		"name":        s.Name,
		"description": tools.ScrubRedact(s.Description),
		"body":        tools.ScrubRedact(s.Body),
	}
	data, truncated := tools.TruncateForModel(payload, deps.Limits.MaxToolBytes)
	sum := fmt.Sprintf("Skill %q loaded", s.Name)
	if truncated {
		sum += tools.OutputTruncatedSuffix
	}
	return tools.Envelope{
		Outcome:   tools.OutcomeOK,
		Summary:   sum,
		Data:      data,
		Truncated: truncated,
	}, nil
}

func invalidArgs(msg string) *tools.Envelope {
	return &tools.Envelope{
		Outcome: tools.OutcomeInvalidArgs,
		Summary: msg,
		Error:   msg,
	}
}
