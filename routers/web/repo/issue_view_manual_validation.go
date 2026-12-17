// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package repo

import (
	"errors"
	"fmt"

	actions_model "gitea.dev/models/actions"
	issues_model "gitea.dev/models/issues"
	"gitea.dev/models/unit"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/util"
	actions_service "gitea.dev/services/actions"
	"gitea.dev/services/context"
)

type issueManualValidation struct {
	Validation *actions_model.ActionRunJobValidation
	Job        *actions_model.ActionRunJob
	JobLink    string
	Decider    *user_model.User
	CanDecide  bool
}

// prepareIssueViewManualValidation shows the manual validation an issue was opened for, and lets its approvers decide.
func prepareIssueViewManualValidation(ctx *context.Context, issue *issues_model.Issue) {
	if issue.IsPull || issue.PosterID != user_model.ActionsUserID { // only the Actions user opens these issues, skip the query for others
		return
	}
	v, err := actions_model.GetRunJobValidationByIssueID(ctx, issue.RepoID, issue.ID)
	if errors.Is(err, util.ErrNotExist) {
		return
	} else if err != nil {
		ctx.ServerErrorAuto(err)
		return
	}
	job, err := actions_model.GetRunJobByRepoAndID(ctx, v.RepoID, v.JobID) // deleting a run deletes its validations
	if err != nil {
		ctx.ServerErrorAuto(err)
		return
	}
	data := &issueManualValidation{
		Validation: v,
		Job:        job,
		JobLink:    fmt.Sprintf("%s/actions/runs/%d/jobs/%d", ctx.Repo.RepoLink, job.RunID, job.ID),
	}
	if v.DeciderID != 0 {
		if _, data.Decider, err = user_model.GetPossibleUserByID(ctx, v.DeciderID); err != nil {
			ctx.ServerErrorAuto(err)
			return
		}
	}
	if ctx.Doer != nil && v.Decision == actions_model.ValidationPending && job.Status == actions_model.StatusRunning && ctx.Repo.Permission.CanWrite(unit.TypeActions) {
		if data.CanDecide, err = actions_service.CanDecideManualValidation(ctx, ctx.Doer, v); err != nil {
			ctx.ServerErrorAuto(err)
			return
		}
	}
	ctx.Data["ManualValidation"] = data
}
