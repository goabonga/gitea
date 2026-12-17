// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package integration

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	runnerv1 "gitea.dev/actionslib/runner/v1"
	actions_model "gitea.dev/models/actions"
	auth_model "gitea.dev/models/auth"
	issues_model "gitea.dev/models/issues"
	"gitea.dev/models/unittest"
	user_model "gitea.dev/models/user"
	api "gitea.dev/modules/structs"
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
      job-message:
        approved: "Approved by **{decided-by}**: {comment}"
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
		assert.Empty(t, viewResp.State.CurrentJob.ManualValidation.MessageHTML) // no job-message for the pending state
		// the graph offers to review the waiting job
		for _, job := range viewResp.State.Run.Jobs {
			assert.Equal(t, job.ID == validate.ID, job.ManualValidation != nil && job.ManualValidation.CanDecide, job.Name)
		}

		// user4 cannot write to Actions in this repository
		user4Session := loginUser(t, "user4")
		user4Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "approve"}), http.StatusNotFound)

		user2Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "maybe"}), http.StatusBadRequest)
		user2Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "approve", "comment": xssComment}), http.StatusOK)
		user2Session.MakeRequest(t, NewRequestWithValues(t, "POST", jobLink+"/validate", map[string]string{"decision": "reject"}), http.StatusBadRequest)

		assert.Equal(t, actions_model.StatusSuccess, unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{ID: validate.ID}).Status)
		task := runner.fetchTask(t)
		_, deploy, _ := getTaskAndJobAndRunByTaskID(t, task.Id)
		assert.Equal(t, "deploy", deploy.JobID)

		resp = user2Session.MakeRequest(t, NewRequest(t, "POST", jobLink), http.StatusOK)
		viewResp = DecodeJSON(t, resp, &actions_web.ViewResponse{})
		require.NotNil(t, viewResp.State.CurrentJob.ManualValidation.Decider)
		assert.Equal(t, "approved", viewResp.State.CurrentJob.ManualValidation.Decision)
		assert.Equal(t, xssComment, viewResp.State.CurrentJob.ManualValidation.Comment)
		assert.False(t, viewResp.State.CurrentJob.ManualValidation.CanDecide)
		assert.Contains(t, string(viewResp.State.CurrentJob.ManualValidation.MessageHTML), "Approved by <strong>user2</strong>")
		assertNoXSS(t, string(viewResp.State.CurrentJob.ManualValidation.MessageHTML))
	})
}

func TestAPIActionsManualValidation(t *testing.T) {
	onGiteaRun(t, func(t *testing.T, u *url.URL) {
		user2 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})
		user2Session := loginUser(t, user2.Name)
		user2Token := getTokenForLoggedInUser(t, user2Session, auth_model.AccessTokenScopeWriteRepository, auth_model.AccessTokenScopeWriteUser)
		user4Token := getUserToken(t, "user4", auth_model.AccessTokenScopeWriteRepository)

		repo := createActionsTestRepo(t, user2Token, "api-actions-manual-validation", false)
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
      instructions: Deploy?
      approvers: user2
      timeout-minutes: 60
      create-issue: true
      message:
        pending: Please check **{job}**
        rejected: "Rejected: {comment}"
  deploy:
    needs: validate
    runs-on: ubuntu-latest
    steps:
      - run: echo deploy
`
		opts := getWorkflowCreateFileOptions(user2, repo.DefaultBranch, "create "+workflowTreePath, workflowContent)
		createWorkflowFile(t, user2Token, user2.Name, repo.Name, workflowTreePath, opts)
		validate := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RepoID: repo.ID, JobID: "validate"})
		deploy := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RepoID: repo.ID, JobID: "deploy"})

		link := fmt.Sprintf("/api/v1/repos/%s/%s/actions/jobs/%d/validation", user2.Name, repo.Name, validate.ID)
		resp := MakeRequest(t, NewRequest(t, "GET", link).AddTokenAuth(user2Token), http.StatusOK)
		v := DecodeJSON(t, resp, &api.ActionManualValidation{})
		assert.Equal(t, "pending", v.State)
		assert.Equal(t, "Deploy?", v.Instructions)
		assert.NotNil(t, v.Deadline)
		assert.Nil(t, v.DecidedBy)
		validation, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		require.NoError(t, err)
		issue := unittest.AssertExistsAndLoadBean(t, &issues_model.Issue{ID: validation.IssueID, PosterID: user_model.ActionsUserID, IsClosed: false})
		unittest.AssertExistsAndLoadBean(t, &issues_model.IssueAssignees{IssueID: issue.ID, AssigneeID: user2.ID})
		issueLink := fmt.Sprintf("/%s/%s/issues/%d", user2.Name, repo.Name, issue.Index)
		htmlDoc := NewHTMLParser(t, user2Session.MakeRequest(t, NewRequest(t, "GET", issueLink), http.StatusOK).Body)
		assert.Equal(t, fmt.Sprintf("/%s/%s/actions/runs/%d/jobs/%d/validate", user2.Name, repo.Name, validate.RunID, validate.ID),
			htmlDoc.doc.Find(".issue-manual-validation form").AttrOr("action", ""))
		htmlDoc = NewHTMLParser(t, loginUser(t, "user4").MakeRequest(t, NewRequest(t, "GET", issueLink), http.StatusOK).Body)
		assert.Equal(t, "Please check validate", strings.TrimSpace(htmlDoc.doc.Find(".issue-manual-validation .markup").Text()))
		assert.Equal(t, 0, htmlDoc.doc.Find(".issue-manual-validation form").Length())

		MakeRequest(t, NewRequest(t, "GET", fmt.Sprintf("/api/v1/repos/%s/%s/actions/jobs/%d/validation", user2.Name, repo.Name, deploy.ID)).AddTokenAuth(user2Token), http.StatusNotFound)
		MakeRequest(t, NewRequestWithJSON(t, "POST", link, &api.DecideActionManualValidationOption{State: "approved"}).AddTokenAuth(user4Token), http.StatusForbidden)
		MakeRequest(t, NewRequestWithJSON(t, "POST", link, &api.DecideActionManualValidationOption{State: "maybe"}).AddTokenAuth(user2Token), http.StatusUnprocessableEntity)

		resp = MakeRequest(t, NewRequestWithJSON(t, "POST", link, &api.DecideActionManualValidationOption{State: "rejected", Comment: xssComment}).AddTokenAuth(user2Token), http.StatusOK)
		v = DecodeJSON(t, resp, &api.ActionManualValidation{})
		assert.Equal(t, "rejected", v.State)
		assert.Equal(t, xssComment, v.Comment)
		require.NotNil(t, v.DecidedBy)
		assert.Equal(t, user2.Name, v.DecidedBy.UserName)
		assert.NotNil(t, v.DecidedAt)
		assert.Equal(t, actions_model.StatusFailure, unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{ID: validate.ID}).Status)
		assert.True(t, unittest.AssertExistsAndLoadBean(t, &issues_model.Issue{ID: issue.ID}).IsClosed)
		issueHTML := user2Session.MakeRequest(t, NewRequest(t, "GET", issueLink), http.StatusOK).Body.String()
		panelHTML, err := NewHTMLParser(t, bytes.NewBufferString(issueHTML)).doc.Find(".issue-manual-validation .markup").Html()
		require.NoError(t, err)
		assert.Contains(t, panelHTML, "Rejected:")
		assertNoXSS(t, panelHTML)
		htmlDoc = NewHTMLParser(t, bytes.NewBufferString(issueHTML)) // the close comment quotes the comment of the decision
		assert.Zero(t, htmlDoc.doc.Find(".comment-list [onerror], .comment-list a[href^='javascript:']").Length())
		assert.NotContains(t, issueHTML, "<script>alert(1)</script>")

		MakeRequest(t, NewRequestWithJSON(t, "POST", link, &api.DecideActionManualValidationOption{State: "approved"}).AddTokenAuth(user2Token), http.StatusConflict)
	})
}

func TestActionsManualValidationAfterJobs(t *testing.T) {
	onGiteaRun(t, func(t *testing.T, u *url.URL) {
		user2 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})
		token := getUserToken(t, user2.Name, auth_model.AccessTokenScopeWriteRepository, auth_model.AccessTokenScopeWriteUser)
		repo := createActionsTestRepo(t, token, "actions-manual-validation-after-jobs", false)
		runner := newMockRunner()
		runner.registerAsRepoRunner(t, user2.Name, repo.Name, "mock-runner", []string{"ubuntu-latest"}, false)

		pushWorkflow := func(t *testing.T, name string) *actions_model.ActionRunJob {
			treePath := ".gitea/workflows/" + name + ".yml"
			content := `name: ` + name + `
on:
  push:
    paths:
      - '` + treePath + `'
jobs:
  build:
    runs-on: ubuntu-latest
    outputs:
      version: ${{ steps.v.outputs.version }}
    steps:
      - id: v
        run: echo "version=1.2.3" >> "$GITHUB_OUTPUT"
  validate:
    needs: build
    uses: gitea/manual-validation
    with:
      instructions: Deploy ${{ needs.build.outputs.version }}?
`
			createWorkflowFile(t, token, user2.Name, repo.Name, treePath, getWorkflowCreateFileOptions(user2, repo.DefaultBranch, "create "+treePath, content))
			run := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRun{RepoID: repo.ID, WorkflowID: name + ".yml"})
			validate := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RunID: run.ID, JobID: "validate"})
			assert.False(t, validate.Status.IsRunning()) // waits for build
			unittest.AssertNotExistsBean(t, &actions_model.ActionRunJobValidation{JobID: validate.ID})
			return validate
		}
		waitForStatus := func(t *testing.T, job *actions_model.ActionRunJob, status actions_model.Status) {
			require.Eventually(t, func() bool {
				return unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{ID: job.ID}).Status == status
			}, 10*time.Second, 100*time.Millisecond)
		}

		t.Run("starts after its needs succeed", func(t *testing.T) {
			validate := pushWorkflow(t, "succeed")
			runner.execTask(t, runner.fetchTask(t, 10*time.Second), &mockTaskOutcome{
				result:  runnerv1.Result_RESULT_SUCCESS,
				outputs: map[string]string{"version": "1.2.3"},
			})
			waitForStatus(t, validate, actions_model.StatusRunning)
			v, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
			require.NoError(t, err)
			assert.Equal(t, "Deploy 1.2.3?", v.Instructions)
		})

		t.Run("is skipped when its needs fail", func(t *testing.T) {
			validate := pushWorkflow(t, "fail")
			runner.execTask(t, runner.fetchTask(t, 10*time.Second), &mockTaskOutcome{result: runnerv1.Result_RESULT_FAILURE})
			waitForStatus(t, validate, actions_model.StatusSkipped)
			unittest.AssertNotExistsBean(t, &actions_model.ActionRunJobValidation{JobID: validate.ID})
		})
	})
}

func TestActionsManualValidationSeveral(t *testing.T) {
	onGiteaRun(t, func(t *testing.T, u *url.URL) {
		user2 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})
		session := loginUser(t, user2.Name)
		token := getTokenForLoggedInUser(t, session, auth_model.AccessTokenScopeWriteRepository, auth_model.AccessTokenScopeWriteUser)
		repo := createActionsTestRepo(t, token, "actions-manual-validation-several", false)
		runner := newMockRunner()
		runner.registerAsRepoRunner(t, user2.Name, repo.Name, "mock-runner", []string{"ubuntu-latest"}, false)

		treePath := ".gitea/workflows/deploy.yml"
		content := `name: deploy
on:
  push:
    paths:
      - '` + treePath + `'
jobs:
  validate-staging:
    uses: gitea/manual-validation
  deploy-staging:
    needs: validate-staging
    runs-on: ubuntu-latest
    steps:
      - run: ./deploy.sh staging
  validate-production:
    needs: deploy-staging
    uses: gitea/manual-validation
  deploy-production:
    needs: validate-production
    runs-on: ubuntu-latest
    steps:
      - run: ./deploy.sh production
  validate-audit:
    uses: gitea/manual-validation
`
		createWorkflowFile(t, token, user2.Name, repo.Name, treePath, getWorkflowCreateFileOptions(user2, repo.DefaultBranch, "create "+treePath, content))
		job := func(jobID string) *actions_model.ActionRunJob {
			return unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RepoID: repo.ID, JobID: jobID})
		}
		approve := func(t *testing.T, jobID string) {
			j := job(jobID)
			session.MakeRequest(t, NewRequestWithValues(t, "POST", fmt.Sprintf("/%s/%s/actions/runs/%d/jobs/%d/validate", user2.Name, repo.Name, j.RunID, j.ID),
				map[string]string{"decision": "approve"}), http.StatusOK)
		}
		runDeploy := func(t *testing.T, jobID string) {
			task := runner.fetchTask(t, 10*time.Second)
			_, taskJob, _ := getTaskAndJobAndRunByTaskID(t, task.Id)
			require.Equal(t, jobID, taskJob.JobID)
			runner.execTask(t, task, &mockTaskOutcome{result: runnerv1.Result_RESULT_SUCCESS})
		}

		// both validations without needs wait at the same time, each on its own
		assert.Equal(t, actions_model.StatusRunning, job("validate-staging").Status)
		assert.Equal(t, actions_model.StatusRunning, job("validate-audit").Status)
		assert.False(t, job("validate-production").Status.IsRunning())
		runner.fetchNoTask(t)

		approve(t, "validate-staging")
		runDeploy(t, "deploy-staging")
		require.Eventually(t, func() bool { return job("validate-production").Status.IsRunning() }, 10*time.Second, 100*time.Millisecond)
		runner.fetchNoTask(t)

		approve(t, "validate-production")
		runDeploy(t, "deploy-production")
		assert.Equal(t, actions_model.StatusRunning, job("validate-audit").Status) // still waiting for its own decision
		unittest.AssertCount(t, &actions_model.ActionRunJobValidation{RunID: job("validate-audit").RunID}, 3)
	})
}

// xssComment is a decision comment that the templates of a manual validation insert into rendered markdown.
const xssComment = `<script>alert(1)</script><img src=x onerror=alert(1)>[x](javascript:alert(1))`

func assertNoXSS(t *testing.T, renderedHTML string) {
	for _, unsafe := range []string{"<script", "onerror", "javascript:"} {
		assert.NotContains(t, renderedHTML, unsafe)
	}
}
