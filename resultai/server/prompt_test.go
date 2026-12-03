// Copyright 2025 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package server

import (
	"context"
	"errors"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	pb "go.chromium.org/luci/resultai/proto/v1"
)

// mockLLMClient implements llm.Client for testing
type mockLLMClient struct {
	responseText string
	err          error
}

func (m *mockLLMClient) GenerateContent(ctx context.Context, prompt string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.responseText, nil
}

func TestExecutePrompt(t *testing.T) {
	t.Parallel()

	t.Run("Success", func(t *testing.T) {
		mockClient := &mockLLMClient{
			responseText: "AI generated response",
		}
		server := &PromptServer{LlmClient: mockClient}

		req := &pb.ExecutePromptRequest{
			Name: "promptTemplates/compile_failure",
			PromptParams: map[string]string{
				"failure":   "compilation error in main.cpp",
				"blamelist": "commit abc123, commit def456",
			},
		}

		resp, err := server.ExecutePrompt(context.Background(), req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.PromptOutput, should.Equal("AI generated response"))
	})

	t.Run("Invalid prompt name format", func(t *testing.T) {
		mockClient := &mockLLMClient{}
		server := &PromptServer{LlmClient: mockClient}

		req := &pb.ExecutePromptRequest{
			Name: "invalid/format/name",
		}

		resp, err := server.ExecutePrompt(context.Background(), req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, resp, should.BeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("invalid prompt template name format"))
	})

	t.Run("Template file not found", func(t *testing.T) {
		mockClient := &mockLLMClient{}
		server := &PromptServer{LlmClient: mockClient}

		req := &pb.ExecutePromptRequest{
			Name: "promptTemplates/nonexistent",
		}

		resp, err := server.ExecutePrompt(context.Background(), req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, resp, should.BeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("failed to load prompt template"))
	})

	t.Run("LLM client error", func(t *testing.T) {
		mockClient := &mockLLMClient{
			err: errors.New("mock LLM client error"),
		}
		server := &PromptServer{LlmClient: mockClient}

		req := &pb.ExecutePromptRequest{
			Name: "promptTemplates/compile_failure",
			PromptParams: map[string]string{
				"failure":   "compilation error",
				"blamelist": "commit abc123",
			},
		}

		resp, err := server.ExecutePrompt(context.Background(), req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, resp, should.BeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("failed to generate content"))
	})
}

func TestProcessTemplate(t *testing.T) {
	t.Parallel()

	server := &PromptServer{}
	cases := []struct {
		name     string
		template string
		params   map[string]string
		want     string
		wantErr  string
	}{
		{
			name:     "Success",
			template: "Hello {{.Name}}, error: {{.Error}}",
			params: map[string]string{
				"Name":  "John",
				"Error": "build failed",
			},
			want: "Hello John, error: build failed",
		},
		{
			name:     "Invalid template syntax",
			template: "Hello {{.Name",
			params:   map[string]string{"Name": "John"},
			wantErr:  "failed to parse template",
		},
		{
			// Go templates don't fail on missing keys by default, they just use zero value
			name:     "Missing parameter - should succeed with empty value",
			template: "Hello {{.Name}}, error: {{.MissingParam}}",
			params:   map[string]string{"Name": "John"},
			want:     "Hello John, error: <no value>",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := server.processTemplate(tc.template, tc.params)
			if tc.wantErr != "" {
				assert.Loosely(t, err, should.NotBeNil)
				assert.Loosely(t, result, should.BeEmpty)
				assert.Loosely(t, err.Error(), should.ContainSubstring(tc.wantErr))
				return
			}
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, result, should.Equal(tc.want))
		})
	}
}

func TestGetPromptTemplate(t *testing.T) {
	t.Parallel()

	t.Run("Success with existing template", func(t *testing.T) {
		// Test with the actual compile_failure.md file
		content, err := GetPromptTemplate("compile_failure")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, content, should.ContainSubstring("Software engineer"))
		assert.Loosely(t, content, should.ContainSubstring("{{.failure}}"))
		assert.Loosely(t, content, should.ContainSubstring("{{.blamelist}}"))
	})

	t.Run("File not found", func(t *testing.T) {
		content, err := GetPromptTemplate("nonexistent")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, content, should.BeEmpty)
		assert.Loosely(t, err.Error(), should.ContainSubstring("template file not found"))
	})
}
