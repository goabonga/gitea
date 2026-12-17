// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	actions_model "gitea.dev/models/actions"
	auth_model "gitea.dev/models/auth"
	"gitea.dev/models/unittest"
	user_model "gitea.dev/models/user"
	actions_web "gitea.dev/routers/web/repo/actions"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActionsManualValidation(t *testing.T) {
	onGiteaRun(t, func(t *testing.T, u *url.URL) {
		user2 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})
		user2Session := loginUser(t, user2.Name)
		user2Token := getTokenForLoggedInUser(t, user2Session, auth_model.AccessTokenScopeWriteRepository, auth_model.AccessTokenScopeWriteUser)

		repo := createActionsTestRepo(t, user2Token, "actions-manual-validation", false)
		runner := newMockRunner()
		runner.registerAsRepoRunner(t, user2.Name, repo.Name, "mock-runner", []string{"ubuntu-latest"}, false)

		workflowTreePath := ".gitea/workflows/deploy.yml"
		workflowContent := `name: deploy
on:
  push:
    paths:
      - '.gitea/workflows/deploy.yml'
jobs:
  validate:
    uses: gitea/manual-validation
    with:
      instructions: Deploy to production?
      approvers: user2
  deploy:
    needs: validate
    runs-on: ubuntu-latest
    steps:
      - run: echo deploy
`
		opts := getWorkflowCreateFileOptions(user2, repo.DefaultBranch, "create "+workflowTreePath, workflowContent)
		createWorkflowFile(t, user2Token, user2.Name, repo.Name, workflowTreePath, opts)

		validate := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RepoID: repo.ID, JobID: "validate"})
		assert.Equal(t, actions_model.StatusRunning, validate.Status)
		runner.fetchNoTask(t)

		jobLink := fmt.Sprintf("/%s/%s/actions/runs/%d/jobs/%d", user2.Name, repo.Name, validate.RunID, validate.ID)
		resp := user2Session.MakeRequest(t, NewRequest(t, "POST", jobLink), http.StatusOK)
		viewResp := DecodeJSON(t, resp, &actions_web.ViewResponse{})
		require.NotNil(t, viewResp.State.CurrentJob.ManualValidation)
		assert.Equal(t, "Deploy to production?", viewResp.State.CurrentJob.ManualValidation.Instructions)
		assert.Equal(t, "pending", viewResp.State.CurrentJob.ManualValidation.Decision)
		assert.True(t, viewResp.State.CurrentJob.ManualValidation.CanDecide)

		// user4 cannot write to Actions in this repository
		user4Session := loginUser(t, "user4")
		user4Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "approve"}), http.StatusNotFound)

		user2Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "maybe"}), http.StatusBadRequest)
		user2Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "approve", "comment": "ship it"}), http.StatusOK)
		user2Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "reject"}), http.StatusBadRequest)

		assert.Equal(t, actions_model.StatusSuccess, unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{ID: validate.ID}).Status)
		task := runner.fetchTask(t)
		_, deploy, _ := getTaskAndJobAndRunByTaskID(t, task.Id)
		assert.Equal(t, "deploy", deploy.JobID)

		resp = user2Session.MakeRequest(t, NewRequest(t, "POST", jobLink), http.StatusOK)
		viewResp = DecodeJSON(t, resp, &actions_web.ViewResponse{})
		require.NotNil(t, viewResp.State.CurrentJob.ManualValidation.Decider)
		assert.Equal(t, "approved", viewResp.State.CurrentJob.ManualValidation.Decision)
		assert.Equal(t, "ship it", viewResp.State.CurrentJob.ManualValidation.Comment)
		assert.False(t, viewResp.State.CurrentJob.ManualValidation.CanDecide)
	})
}
