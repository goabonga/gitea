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
	actionsUser := user_model.NewActionsUser()
	issue := &issues_model.Issue{
		RepoID:   repo.ID,
		Repo:     repo,
		Title:    fmt.Sprintf("Validation requested: %s of run #%d", job.Name, run.Index),
		PosterID: actionsUser.ID,
		Poster:   actionsUser,
		Content:  manualValidationIssueContent(run, job, v),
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
	content, err := manualValidationOutcome(ctx, v)
	if err != nil {
		return err
	}
	actionsUser := user_model.NewActionsUser()
	if _, err := issue_service.CreateIssueComment(ctx, actionsUser, issue.Repo, issue, content, nil); err != nil {
		return fmt.Errorf("closeManualValidationIssue: %w", err)
	}
	return issue_service.CloseIssue(ctx, issue, actionsUser, "")
}

func manualValidationOutcome(ctx context.Context, v *actions_model.ActionRunJobValidation) (string, error) {
	switch {
	case v.Decision == actions_model.ValidationPending:
		return "The job ended without a decision.", nil
	case v.DeciderID == 0:
		return util.Iif(v.Decision == actions_model.ValidationApproved, "Approved", "Rejected") + " automatically when the validation expired.", nil
	}
	_, decider, err := user_model.GetPossibleUserByID(ctx, v.DeciderID)
	if err != nil {
		return "", err
	}
	content := fmt.Sprintf("%s by @%s.", util.Iif(v.Decision == actions_model.ValidationApproved, "Approved", "Rejected"), decider.Name)
	if v.Comment != "" {
		content += "\n\n> " + strings.ReplaceAll(v.Comment, "\n", "\n> ")
	}
	return content, nil
}
