// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package actions

import (
	"testing"

	actions_model "gitea.dev/models/actions"
	audit_model "gitea.dev/models/audit"
	"gitea.dev/models/db"
	issues_model "gitea.dev/models/issues"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unittest"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/setting"
	"gitea.dev/modules/test"
	"gitea.dev/modules/util"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualValidation(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	defer test.MockVariableValue(&EmitJobsIfReadyByRun, func(int64) error { return nil })()

	repo := unittest.AssertExistsAndLoadBean(t, &repo_model.Repository{ID: 1})
	user2 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})
	user4 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 4})
	user5 := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 5})

	insertRun := func(t *testing.T, validateJob string) (validate, deploy *actions_model.ActionRunJob) {
		const commit = "65f1bf27bc3bf70f64657658635e66094edbcb4d"
		content := []byte("on: push\njobs:\n  validate:\n" + validateJob + `
  deploy:
    needs: validate
    runs-on: ubuntu-latest
    steps:
      - run: make deploy
`)
		run := &actions_model.ActionRun{
			RepoID: repo.ID, OwnerID: repo.OwnerID, WorkflowID: "deploy.yaml", TriggerUserID: user2.ID,
			Ref: "refs/heads/master", CommitSHA: commit, WorkflowRepoID: repo.ID, WorkflowCommitSHA: commit,
			Event: "push", TriggerEvent: "push", EventPayload: `{"head_commit":{"id":"` + commit + `"}}`,
		}
		require.NoError(t, PrepareRunAndInsert(t.Context(), content, run, nil))
		validate = unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RunID: run.ID, JobID: "validate"})
		deploy = unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RunID: run.ID, JobID: "deploy"})
		return validate, deploy
	}
	reload := func(job *actions_model.ActionRunJob) *actions_model.ActionRunJob {
		return unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{ID: job.ID})
	}

	t.Run("approve", func(t *testing.T) {
		validate, deploy := insertRun(t, `    uses: gitea/manual-validation
    with:
      instructions: Deploy ${{ github.ref_name }}?
      approvers: user4, org3/team1
`)
		assert.True(t, validate.IsManualValidation)
		assert.False(t, validate.IsReusableCaller)
		assert.Equal(t, actions_model.StatusRunning, validate.Status)
		assert.Equal(t, actions_model.StatusPending, deploy.Status)
		v, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		require.NoError(t, err)
		assert.Equal(t, "Deploy master?", v.Instructions)
		assert.Equal(t, []string{"user4", "org3/team1"}, v.Approvers)
		approvers, err := v.LoadApproverUsers(t.Context())
		require.NoError(t, err)
		require.Len(t, approvers, 2)
		assert.Equal(t, []int64{user4.ID, user2.ID}, []int64{approvers[0].ID, approvers[1].ID})

		for _, tt := range []struct {
			doer *user_model.User
			want bool
		}{{user2, true}, {user4, true}, {user5, false}} {
			canDecide, err := CanDecideManualValidation(t.Context(), tt.doer, v)
			require.NoError(t, err)
			assert.Equal(t, tt.want, canDecide, tt.doer.Name)
		}
		require.ErrorIs(t, DecideManualValidation(t.Context(), user5, validate, true, ""), util.ErrPermissionDenied)

		defer test.MockVariableValue(&setting.Audit.RecordOutput, setting.AuditRecordOutputDatabase)()
		require.NoError(t, DecideManualValidation(t.Context(), user2, validate, true, "looks good"))
		unittest.AssertExistsAndLoadBean(t, &audit_model.Event{Action: audit_model.ActionsValidationApprove, ActorID: user2.ID})
		assert.Equal(t, actions_model.StatusSuccess, reload(validate).Status)
		v, err = actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		require.NoError(t, err)
		assert.Equal(t, actions_model.ValidationApproved, v.Decision)
		assert.Equal(t, user2.ID, v.DeciderID)
		assert.Equal(t, "looks good", v.Comment)
		require.ErrorIs(t, DecideManualValidation(t.Context(), user2, reload(validate), false, ""), util.ErrInvalidArgument)

		require.NoError(t, checkJobsByRunID(t.Context(), validate.RunID))
		assert.Equal(t, actions_model.StatusWaiting, reload(deploy).Status)

		needs, _, err := FindTaskNeeds(t.Context(), reload(deploy))
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"approved": "true", "decided-by": "user2", "comment": "looks good"}, needs["validate"].Outputs)
	})

	t.Run("dependents are not abandoned while waiting", func(t *testing.T) {
		validate, deploy := insertRun(t, "    uses: gitea/manual-validation\n")
		findAbandoned := func() []*actions_model.ActionRunJob {
			jobs, err := db.Find[actions_model.ActionRunJob](t.Context(), actions_model.FindRunJobOptions{
				RunID: validate.RunID, Statuses: []actions_model.Status{actions_model.StatusPending}, ExcludeAwaitingValidation: true,
			})
			require.NoError(t, err)
			return jobs
		}
		assert.Empty(t, findAbandoned())

		require.NoError(t, DecideManualValidation(t.Context(), user2, validate, false, ""))
		jobs := findAbandoned()
		require.Len(t, jobs, 1)
		assert.Equal(t, deploy.ID, jobs[0].ID)
	})

	t.Run("a rerun passes the decision through", func(t *testing.T) {
		validate, deploy := insertRun(t, "    uses: gitea/manual-validation\n")
		require.NoError(t, DecideManualValidation(t.Context(), user2, validate, true, "ok"))
		require.NoError(t, checkJobsByRunID(t.Context(), validate.RunID))
		deploy = reload(deploy)
		deploy.Status = actions_model.StatusFailure
		_, err := actions_model.UpdateRunJob(t.Context(), deploy, nil, "status")
		require.NoError(t, err)

		run := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRun{ID: validate.RunID})
		attempt, err := RerunWorkflowRunJobs(t.Context(), repo, run, user2, []*actions_model.ActionRunJob{deploy})
		require.NoError(t, err)
		passedThrough := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RunAttemptID: attempt.ID, JobID: "validate"})
		assert.Equal(t, actions_model.StatusSuccess, passedThrough.Status)
		_, err = actions_model.GetRunJobValidation(t.Context(), repo.ID, passedThrough.ID)
		require.ErrorIs(t, err, util.ErrNotExist)
		v, err := actions_model.GetEffectiveRunJobValidation(t.Context(), passedThrough)
		require.NoError(t, err)
		assert.Equal(t, validate.ID, v.JobID)
		assert.Equal(t, "ok", v.Comment)
	})

	t.Run("reject", func(t *testing.T) {
		validate, deploy := insertRun(t, "    uses: gitea/manual-validation\n")
		require.NoError(t, DecideManualValidation(t.Context(), user5, validate, false, ""))
		assert.Equal(t, actions_model.StatusFailure, reload(validate).Status)

		require.NoError(t, checkJobsByRunID(t.Context(), validate.RunID))
		assert.Equal(t, actions_model.StatusSkipped, reload(deploy).Status)

		run := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRun{ID: validate.RunID})
		attempt, err := RerunWorkflowRunJobs(t.Context(), repo, run, user2, nil)
		require.NoError(t, err)
		rerun := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRunJob{RunAttemptID: attempt.ID, JobID: "validate"})
		assert.True(t, rerun.IsManualValidation)
		assert.Equal(t, actions_model.StatusRunning, rerun.Status)
		v, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, rerun.ID)
		require.NoError(t, err)
		assert.Equal(t, actions_model.ValidationPending, v.Decision)
	})

	t.Run("expire", func(t *testing.T) {
		expire := func(t *testing.T, job *actions_model.ActionRunJob) *actions_model.ActionRunJobValidation {
			v, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, job.ID)
			require.NoError(t, err)
			assert.Positive(t, v.Deadline)
			_, err = db.GetEngine(t.Context()).Exec("UPDATE action_run_job_validation SET deadline = 1 WHERE id = ?", v.ID)
			require.NoError(t, err)
			require.NoError(t, ExpireManualValidations(t.Context()))
			v, err = actions_model.GetRunJobValidation(t.Context(), repo.ID, job.ID)
			require.NoError(t, err)
			return v
		}

		resumed, _ := insertRun(t, "    uses: gitea/manual-validation\n    with: {timeout-minutes: 60, on-timeout: resume}\n")
		v := expire(t, resumed)
		assert.Equal(t, actions_model.ValidationApproved, v.Decision)
		assert.Zero(t, v.DeciderID)
		assert.Equal(t, actions_model.StatusSuccess, reload(resumed).Status)

		rejected, _ := insertRun(t, "    uses: gitea/manual-validation\n    with: {timeout-minutes: 60}\n")
		assert.Equal(t, actions_model.ValidationRejected, expire(t, rejected).Decision)
		assert.Equal(t, actions_model.StatusFailure, reload(rejected).Status)

		cancelled, _ := insertRun(t, "    uses: gitea/manual-validation\n    with: {timeout-minutes: 60}\n")
		_, err := actions_model.CancelJobs(t.Context(), []*actions_model.ActionRunJob{cancelled}, true)
		require.NoError(t, err)
		assert.Equal(t, actions_model.ValidationPending, expire(t, cancelled).Decision)
		assert.Equal(t, actions_model.StatusCancelled, reload(cancelled).Status)
	})

	t.Run("issue", func(t *testing.T) {
		validate, _ := insertRun(t, `    uses: gitea/manual-validation
    with:
      instructions: Ship it?
      approvers: user2, user5
      create-issue: true
`)
		require.NoError(t, openManualValidationIssue(t.Context(), repo, validate))
		require.NoError(t, openManualValidationIssue(t.Context(), repo, validate)) // a repeated notification opens no second issue
		v, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		require.NoError(t, err)
		issue := unittest.AssertExistsAndLoadBean(t, &issues_model.Issue{ID: v.IssueID, RepoID: repo.ID, PosterID: user_model.ActionsUserID})
		assert.Contains(t, issue.Content, "Ship it?")
		unittest.AssertCount(t, &issues_model.Issue{RepoID: repo.ID, PosterID: user_model.ActionsUserID}, 1)
		unittest.AssertExistsAndLoadBean(t, &issues_model.IssueAssignees{IssueID: issue.ID, AssigneeID: user2.ID})
		unittest.AssertExistsAndLoadBean(t, &issues_model.IssueAssignees{IssueID: issue.ID, AssigneeID: user5.ID})

		require.NoError(t, DecideManualValidation(t.Context(), user2, validate, false, "not now"))
		require.NoError(t, closeManualValidationIssue(t.Context(), reload(validate)))
		assert.True(t, unittest.AssertExistsAndLoadBean(t, &issues_model.Issue{ID: issue.ID}).IsClosed)
		unittest.AssertExistsAndLoadBean(t, &issues_model.Comment{IssueID: issue.ID, PosterID: user_model.ActionsUserID, Type: issues_model.CommentTypeComment, Content: "Rejected by @user2.\n\n> not now"})
	})

	t.Run("issue templates", func(t *testing.T) {
		validate, _ := insertRun(t, `    uses: gitea/manual-validation
    with:
      approvers: user2
      create-issue: true
      issue-title: Ship ${{ github.ref_name }} ({job})
      issue-body: Ask {approvers} at {job-url}
      message:
        pending: Waiting for {approvers}
        approved: OK by {decided-by}, {comment}
      close-comment:
        approved: Shipped, thanks @{decided-by}
`)
		require.NoError(t, openManualValidationIssue(t.Context(), repo, validate))
		v, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		require.NoError(t, err)
		issue := unittest.AssertExistsAndLoadBean(t, &issues_model.Issue{ID: v.IssueID})
		assert.Equal(t, "Ship master (validate)", issue.Title)
		assert.Regexp(t, `^Ask @user2 at http.*/user2/repo1/actions/runs/\d+/jobs/\d+$`, issue.Content)

		run := unittest.AssertExistsAndLoadBean(t, &actions_model.ActionRun{ID: validate.RunID})
		run.Repo = repo
		message, err := RenderManualValidationMessage(t.Context(), run, validate, v, v.Messages)
		require.NoError(t, err)
		assert.Equal(t, "Waiting for @user2", message)

		require.NoError(t, DecideManualValidation(t.Context(), user2, validate, true, "go"))
		validate = reload(validate)
		v, err = actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		require.NoError(t, err)
		message, err = RenderManualValidationMessage(t.Context(), run, validate, v, v.Messages)
		require.NoError(t, err)
		assert.Equal(t, "OK by user2, go", message)
		require.NoError(t, closeManualValidationIssue(t.Context(), validate))
		unittest.AssertExistsAndLoadBean(t, &issues_model.Comment{IssueID: issue.ID, Type: issues_model.CommentTypeComment, Content: "Shipped, thanks @user2"})
	})

	t.Run("invalid", func(t *testing.T) {
		validate, _ := insertRun(t, "    uses: gitea/manual-validation\n    with: {unknown: 1}\n")
		assert.Equal(t, actions_model.StatusFailure, validate.Status)
		_, err := actions_model.GetRunJobValidation(t.Context(), repo.ID, validate.ID)
		assert.ErrorIs(t, err, util.ErrNotExist)
	})
}

func TestManualValidationState(t *testing.T) {
	running := &actions_model.ActionRunJob{Status: actions_model.StatusRunning}
	cancelled := &actions_model.ActionRunJob{Status: actions_model.StatusCancelled}
	for _, tt := range []struct {
		job  *actions_model.ActionRunJob
		v    actions_model.ActionRunJobValidation
		want string
	}{
		{running, actions_model.ActionRunJobValidation{}, "pending"},
		{cancelled, actions_model.ActionRunJobValidation{}, "cancelled"},
		{running, actions_model.ActionRunJobValidation{Decision: actions_model.ValidationApproved, DeciderID: 2}, "approved"},
		{running, actions_model.ActionRunJobValidation{Decision: actions_model.ValidationRejected, DeciderID: 2}, "rejected"},
		{running, actions_model.ActionRunJobValidation{Decision: actions_model.ValidationApproved}, "expired"},
	} {
		assert.Equal(t, tt.want, ManualValidationState(tt.job, &tt.v))
	}
}
