// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package actions

import (
	"context"
	"errors"
	"fmt"
	"strings"

	actions_model "gitea.dev/models/actions"
	issues_model "gitea.dev/models/issues"
	perm_model "gitea.dev/models/perm"
	access_model "gitea.dev/models/perm/access"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unit"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/actions/jobparser"
	"gitea.dev/modules/log"
	"gitea.dev/modules/util"
	issue_service "gitea.dev/services/issue"
)

// openManualValidationIssue opens the issue a running manual validation job asked for, assigned to its approvers.
// The Actions user posts it, so that it never triggers a workflow which could ask for another validation.
func openManualValidationIssue(ctx context.Context, repo *repo_model.Repository, job *actions_model.ActionRunJob) error {
	v, err := actions_model.GetRunJobValidation(ctx, job.RepoID, job.ID)
	if err != nil {
		return err
	}
	if !v.CreateIssue || v.IssueID != 0 {
		return nil
	}
	if !repo.UnitEnabled(ctx, unit.TypeIssues) {
		log.Warn("The manual validation of job %d asks for an issue but the issues of %s are disabled", job.ID, repo.FullName())
		return nil
	}
	run, err := actions_model.GetRunByRepoAndID(ctx, job.RepoID, job.RunID)
	if err != nil {
		return err
	}
	run.Repo = repo

	approvers, err := v.LoadApproverUsers(ctx)
	if err != nil {
		return err
	}
	assigneeIDs := make([]int64, 0, len(approvers))
	for _, approver := range approvers {
		if assignable, err := access_model.CanBeAssigned(ctx, approver, repo); err != nil {
			return err
		} else if assignable {
			assigneeIDs = append(assigneeIDs, approver.ID)
		}
	}

	if err := repo.LoadUnits(ctx); err != nil {
		return err
	}
	perm := access_model.Permission{AccessMode: perm_model.AccessModeAdmin}
	perm.SetUnitsWithDefaultAccessMode(repo.Units, perm_model.AccessModeAdmin)
	values, err := manualValidationTemplateValues(ctx, run, job, v)
	if err != nil {
		return err
	}
	title := fmt.Sprintf("Validation requested: %s of run #%d", job.Name, run.Index)
	if v.IssueTitle != "" {
		title = values.Replace(v.IssueTitle)
	}
	content := manualValidationIssueContent(run, job, v)
	if v.IssueBody != "" {
		content = values.Replace(v.IssueBody)
	}
	actionsUser := user_model.NewActionsUser()
	issue := &issues_model.Issue{
		RepoID:   repo.ID,
		Repo:     repo,
		Title:    util.EllipsisDisplayString(strings.TrimSpace(title), 255),
		PosterID: actionsUser.ID,
		Poster:   actionsUser,
		Content:  content,
	}
	if err := issue_service.NewIssue(ctx, repo, perm, issue, nil, nil, assigneeIDs, nil); err != nil {
		return fmt.Errorf("openManualValidationIssue: %w", err)
	}
	v.IssueID = issue.ID
	return actions_model.UpdateRunJobValidationIssue(ctx, v)
}

func manualValidationIssueContent(run *actions_model.ActionRun, job *actions_model.ActionRunJob, v *actions_model.ActionRunJobValidation) string {
	var sb strings.Builder
	if v.Instructions != "" {
		sb.WriteString(v.Instructions)
		sb.WriteString("\n\n---\n\n")
	}
	fmt.Fprintf(&sb, "The job [%s](%s/jobs/%d) of the run [#%d %s](%s) is waiting for a decision.\n\n",
		job.Name, run.HTMLURL(), job.ID, run.Index, run.Title, run.HTMLURL())
	if len(v.Approvers) == 0 {
		sb.WriteString("Anyone with write access to Actions can decide.")
	} else {
		sb.WriteString("Approvers: @" + strings.Join(v.Approvers, ", @"))
	}
	return sb.String()
}

// closeManualValidationIssue closes the issue of a finished manual validation job with its outcome.
func closeManualValidationIssue(ctx context.Context, job *actions_model.ActionRunJob) error {
	v, err := actions_model.GetRunJobValidation(ctx, job.RepoID, job.ID)
	if errors.Is(err, util.ErrNotExist) {
		return nil // the job was invalid or skipped, or a rerun passed its result through
	} else if err != nil {
		return err
	}
	if v.IssueID == 0 {
		return nil
	}
	issue, err := issues_model.GetIssueByID(ctx, v.IssueID)
	if issues_model.IsErrIssueNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if issue.IsClosed {
		return nil
	}
	if err := issue.LoadRepo(ctx); err != nil {
		return err
	}
	run, err := actions_model.GetRunByRepoAndID(ctx, job.RepoID, job.RunID)
	if err != nil {
		return err
	}
	run.Repo = issue.Repo
	values, err := manualValidationTemplateValues(ctx, run, job, v)
	if err != nil {
		return err
	}
	content := manualValidationOutcome(v, values)
	if tpl, ok := v.CloseComments[ManualValidationState(job, v)]; ok {
		content = values.Replace(tpl)
	}
	actionsUser := user_model.NewActionsUser()
	if _, err := issue_service.CreateIssueComment(ctx, actionsUser, issue.Repo, issue, content, nil); err != nil {
		return fmt.Errorf("closeManualValidationIssue: %w", err)
	}
	return issue_service.CloseIssue(ctx, issue, actionsUser, "")
}

func manualValidationOutcome(v *actions_model.ActionRunJobValidation, values *strings.Replacer) string {
	decision := util.Iif(v.Decision == actions_model.ValidationApproved, "Approved", "Rejected")
	switch {
	case v.Decision == actions_model.ValidationPending:
		return "The job ended without a decision."
	case v.DeciderID == 0:
		return decision + " automatically when the validation expired."
	case v.Comment == "":
		return values.Replace(decision + " by @{decided-by}.")
	}
	return values.Replace(decision+" by @{decided-by}.") + "\n\n> " + strings.ReplaceAll(v.Comment, "\n", "\n> ")
}

// ManualValidationState returns the state of a validation that picks its message and its close comment.
func ManualValidationState(job *actions_model.ActionRunJob, v *actions_model.ActionRunJobValidation) string {
	switch {
	case v.Decision == actions_model.ValidationPending:
		return util.Iif(job.Status.IsDone(), jobparser.ManualValidationCancelled, jobparser.ManualValidationPending)
	case v.DeciderID == 0:
		return jobparser.ManualValidationExpired
	case v.Decision == actions_model.ValidationApproved:
		return jobparser.ManualValidationApproved
	}
	return jobparser.ManualValidationRejected
}

// manualValidationTemplateValues replaces the placeholders of the templates, which hold what is only known after the job started.
func manualValidationTemplateValues(ctx context.Context, run *actions_model.ActionRun, job *actions_model.ActionRunJob, v *actions_model.ActionRunJobValidation) (*strings.Replacer, error) {
	decidedBy := ""
	if v.DeciderID != 0 {
		_, decider, err := user_model.GetPossibleUserByID(ctx, v.DeciderID)
		if err != nil {
			return nil, err
		}
		decidedBy = decider.Name
	}
	approvers := ""
	if len(v.Approvers) > 0 {
		approvers = "@" + strings.Join(v.Approvers, ", @")
	}
	return strings.NewReplacer(
		"{job}", job.Name,
		"{job-url}", fmt.Sprintf("%s/jobs/%d", run.HTMLURL(ctx), job.ID),
		"{run-url}", run.HTMLURL(ctx),
		"{approvers}", approvers,
		"{decision}", v.Decision.String(),
		"{decided-by}", decidedBy,
		"{comment}", v.Comment,
	), nil
}

// RenderManualValidationMessage returns the message of templates for the current state of a validation, empty for the default one.
// templates are the Messages or the JobMessages of the validation.
func RenderManualValidationMessage(ctx context.Context, run *actions_model.ActionRun, job *actions_model.ActionRunJob, v *actions_model.ActionRunJobValidation, templates map[string]string) (string, error) {
	tpl, ok := templates[ManualValidationState(job, v)]
	if !ok {
		return "", nil
	}
	values, err := manualValidationTemplateValues(ctx, run, job, v)
	if err != nil {
		return "", err
	}
	return values.Replace(tpl), nil
}
