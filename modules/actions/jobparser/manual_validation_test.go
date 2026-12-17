// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package jobparser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestManualValidationWorkflow(t *testing.T) {
	content := []byte(`on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - run: make
  validate:
    needs: build
    uses: gitea/manual-validation
    with:
      instructions: Check the staging deployment
      approvers: alice, org/ops
  deploy:
    needs: validate
    runs-on: ubuntu-latest
    steps:
      - run: make deploy
`)
	_, err := ValidateWorkflowStatic(content)
	require.NoError(t, err)
	jobs, err := Parse(content)
	require.NoError(t, err)
	require.Len(t, jobs, 3)
	id, job := jobs[1].Job()
	assert.Equal(t, "validate", id)
	assert.True(t, IsManualValidationUses(job.Uses))
}

func TestResolveManualValidation(t *testing.T) {
	results := map[string]*JobResult{
		"validate": {Needs: []string{"build"}},
		"build":    {Result: "success", Outputs: map[string]string{"version": "1.2.3"}},
	}
	for _, tt := range []struct {
		job     string
		want    *ManualValidation
		wantErr string
	}{
		{job: "uses: gitea/manual-validation", want: &ManualValidation{}},
		{
			job:  "with: {instructions: 'Deploy ${{ needs.build.outputs.version }}?', approvers: \"alice, org/ops\\nbob\"}",
			want: &ManualValidation{Instructions: "Deploy 1.2.3?", Approvers: []string{"alice", "org/ops", "bob"}},
		},
		{job: "with: {approvers: [alice, ' org/ops ']}", want: &ManualValidation{Approvers: []string{"alice", "org/ops"}}},
		{job: "with: {approvers: [1]}", wantErr: "approvers: expected a string"},
		{job: "with: {timeout-minutes: 30, on-timeout: resume}", want: &ManualValidation{TimeoutMinutes: 30, ResumeOnTimeout: true}},
		{job: "with: {timeout-minutes: 1, on-timeout: reject}", want: &ManualValidation{TimeoutMinutes: 1}},
		{job: "with: {timeout-minutes: 0}", wantErr: "timeout-minutes: expected a positive whole number"},
		{job: "with: {timeout-minutes: 1.5}", wantErr: "timeout-minutes: expected a positive whole number"},
		{job: "with: {timeout-minutes: '10'}", wantErr: "timeout-minutes: expected a positive whole number"},
		{job: "with: {on-timeout: skip}", wantErr: "on-timeout: expected reject or resume"},
		{job: "with: {create-issue: true}", want: &ManualValidation{CreateIssue: true}},
		{job: "with: {create-issue: \"${{ 'true' }}\"}", want: &ManualValidation{CreateIssue: true}},
		{job: "with: {create-issue: yes please}", wantErr: "create-issue: expected true or false"},
		{
			job:  "with: {create-issue: true, issue-title: 'Ship ${{ needs.build.outputs.version }}', issue-body: 'See {job-url}', close-comment: {approved: 'OK {decided-by}'}}",
			want: &ManualValidation{CreateIssue: true, IssueTitle: "Ship 1.2.3", IssueBody: "See {job-url}", CloseComments: map[string]string{"approved": "OK {decided-by}"}},
		},
		{
			job:  "with: {message: 'State: {decision}'}",
			want: &ManualValidation{Messages: map[string]string{"pending": "State: {decision}", "approved": "State: {decision}", "rejected": "State: {decision}", "expired": "State: {decision}", "cancelled": "State: {decision}"}},
		},
		{job: "with: {job-message: {approved: 'By {decided-by}'}}", want: &ManualValidation{JobMessages: map[string]string{"approved": "By {decided-by}"}}},
		{job: "with: {message: {done: x}}", wantErr: `message: unknown state "done"`},
		{job: "with: {create-issue: true, close-comment: {pending: x}}", wantErr: `close-comment: unknown state "pending"`},
		{job: "with: {message: [x]}", wantErr: "message: expected a string or a mapping of states"},
		{job: "with: {issue-title: x}", wantErr: "need create-issue: true"},
		{job: "with: {timeout: 5}", wantErr: `unknown manual validation input "timeout"`},
		{job: "{runs-on: ubuntu-latest}", wantErr: "cannot have runs-on or steps"},
		{job: "{steps: [{run: make}]}", wantErr: "cannot have runs-on or steps"},
	} {
		var job Job
		require.NoError(t, yaml.Unmarshal([]byte(tt.job), &job))
		got, err := ResolveManualValidation("validate", &job, nil, results, nil, nil)
		if tt.wantErr != "" {
			assert.ErrorContains(t, err, tt.wantErr, tt.job)
			continue
		}
		require.NoError(t, err, tt.job)
		assert.Equal(t, tt.want, got, tt.job)
	}
}
