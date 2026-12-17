// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package actions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	actions_model "gitea.dev/models/actions"
	audit_model "gitea.dev/models/audit"
	"gitea.dev/models/db"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/actions/jobparser"
	"gitea.dev/modules/timeutil"
	"gitea.dev/modules/util"
	"gitea.dev/services/audit"

	"xorm.io/builder"
)

// ErrManualValidationNotAllowed is returned when the doer is not one of a validation's approvers.
var ErrManualValidationNotAllowed = util.NewPermissionDeniedErrorf("you are not an approver of this validation")

// startManualValidation opens the validation of a ready manual validation job and marks the job running.
// An invalid job fails, it reports whether the job left the waiting statuses.
func startManualValidation(ctx context.Context, run *actions_model.ActionRun, attempt *actions_model.ActionRunAttempt, job *actions_model.ActionRunJob, vars map[string]string) (bool, error) {
	spec, err := resolveManualValidation(ctx, run, attempt, job, vars)
	if errors.Is(err, util.ErrInvalidArgument) {
		if err := upsertJobErrorSummary(ctx, job, "with", err); err != nil {
			return false, err
		}
		return finishManualValidationJob(ctx, job, actions_model.StatusFailure)
	} else if err != nil {
		return false, err
	}

	v := &actions_model.ActionRunJobValidation{
		RepoID:          job.RepoID,
		RunID:           job.RunID,
		JobID:           job.ID,
		Instructions:    spec.Instructions,
		Approvers:       spec.Approvers,
		ResumeOnTimeout: spec.ResumeOnTimeout,
		CreateIssue:     spec.CreateIssue,
		IssueTitle:      spec.IssueTitle,
		IssueBody:       spec.IssueBody,
		Messages:        spec.Messages,
		JobMessages:     spec.JobMessages,
		CloseComments:   spec.CloseComments,
	}
	now := timeutil.TimeStampNow()
	if spec.TimeoutMinutes > 0 {
		v.Deadline = now.AddDuration(time.Duration(spec.TimeoutMinutes) * time.Minute)
	}
	if err := db.Insert(ctx, v); err != nil {
		return false, fmt.Errorf("startManualValidation: insert validation of job %d: %w", job.ID, err)
	}
	job.Status = actions_model.StatusRunning
	job.Started = now
	n, err := actions_model.UpdateRunJob(ctx, job, builder.In("status", actions_model.StatusBlocked, actions_model.StatusWaiting), "status", "started")
	if err != nil {
		return false, err
	} else if n != 1 {
		return false, fmt.Errorf("startManualValidation: job %d has changed", job.ID)
	}
	return true, nil
}

func resolveManualValidation(ctx context.Context, run *actions_model.ActionRun, attempt *actions_model.ActionRunAttempt, job *actions_model.ActionRunJob, vars map[string]string) (*jobparser.ManualValidation, error) {
	parsedJob, err := job.ParseJob()
	if err != nil {
		return nil, util.NewInvalidArgumentErrorf("%v", err)
	}
	jobResults, err := findJobNeedsAndFillJobResults(ctx, job)
	if err != nil {
		return nil, err
	}
	inputs, err := getInputsForJob(ctx, run, job)
	if err != nil {
		return nil, err
	}
	if err := run.LoadAttributes(ctx); err != nil {
		return nil, err
	}
	spec, err := jobparser.ResolveManualValidation(job.JobID, parsedJob, GenerateGiteaContext(ctx, run, attempt, job), jobResults, vars, inputs)
	if err != nil {
		return nil, util.NewInvalidArgumentErrorf("%v", err)
	}
	return spec, nil
}

func finishManualValidationJob(ctx context.Context, job *actions_model.ActionRunJob, status actions_model.Status) (bool, error) {
	job.Status = status
	job.Stopped = timeutil.TimeStampNow()
	n, err := actions_model.UpdateRunJob(ctx, job, builder.In("status", actions_model.StatusBlocked, actions_model.StatusWaiting, actions_model.StatusRunning), "status", "stopped")
	return n == 1, err
}

// manualValidationOutputs returns the outputs a manual validation job gives its dependents.
func manualValidationOutputs(ctx context.Context, job *actions_model.ActionRunJob) (map[string]string, error) {
	v, err := actions_model.GetEffectiveRunJobValidation(ctx, job)
	if errors.Is(err, util.ErrNotExist) {
		return map[string]string{}, nil // an invalid or skipped job never asked for a validation
	} else if err != nil {
		return nil, err
	}
	outputs := map[string]string{
		"approved":   strconv.FormatBool(v.Decision == actions_model.ValidationApproved),
		"decided-by": "",
		"comment":    v.Comment,
	}
	if v.DeciderID != 0 {
		_, decider, err := user_model.GetPossibleUserByID(ctx, v.DeciderID)
		if err != nil {
			return nil, err
		}
		outputs["decided-by"] = decider.Name
	}
	return outputs, nil
}

// CanDecideManualValidation reports whether doer is one of the validation's approvers.
// Callers check the Actions write permission, which every approver needs.
func CanDecideManualValidation(ctx context.Context, doer *user_model.User, v *actions_model.ActionRunJobValidation) (bool, error) {
	if len(v.Approvers) == 0 {
		return true, nil
	}
	approvers, err := v.LoadApproverUsers(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(approvers, func(u *user_model.User) bool { return u.ID == doer.ID }), nil
}

// DecideManualValidation approves or rejects a running manual validation job, which then succeeds or fails.
func DecideManualValidation(ctx context.Context, doer *user_model.User, job *actions_model.ActionRunJob, approve bool, comment string) error {
	if !job.IsManualValidation || job.Status != actions_model.StatusRunning {
		return util.NewInvalidArgumentErrorf("job %d is not waiting for a validation", job.ID)
	}
	v, err := actions_model.GetRunJobValidation(ctx, job.RepoID, job.ID)
	if err != nil {
		return err
	}
	if canDecide, err := CanDecideManualValidation(ctx, doer, v); err != nil {
		return err
	} else if !canDecide {
		return ErrManualValidationNotAllowed
	}
	if err := decideManualValidation(ctx, job, v, doer.ID, approve, comment); err != nil {
		return err
	}
	if err := job.LoadRepo(ctx); err != nil {
		return err
	}
	audit.RecordAs(ctx, doer, util.Iif(approve, audit_model.ActionsValidationApprove, audit_model.ActionsValidationReject), job.Repo,
		"job", job.Name, "run_id", job.RunID)
	return nil
}

// ExpireManualValidations approves or rejects the validations whose deadline has passed, as each of them asks.
func ExpireManualValidations(ctx context.Context) error {
	validations, err := actions_model.FindExpiredRunJobValidations(ctx, timeutil.TimeStampNow())
	if err != nil {
		return err
	}
	for _, v := range validations {
		job, err := actions_model.GetRunJobByRepoAndID(ctx, v.RepoID, v.JobID)
		if err != nil {
			return err
		}
		// a user may have decided since the query
		if err := decideManualValidation(ctx, job, v, 0, v.ResumeOnTimeout, ""); err != nil && !errors.Is(err, util.ErrInvalidArgument) {
			return err
		}
	}
	return nil
}

func decideManualValidation(ctx context.Context, job *actions_model.ActionRunJob, v *actions_model.ActionRunJobValidation, deciderID int64, approve bool, comment string) error {
	if err := db.WithTx(ctx, func(ctx context.Context) error {
		v.Decision = util.Iif(approve, actions_model.ValidationApproved, actions_model.ValidationRejected)
		v.DeciderID = deciderID
		v.Comment = comment
		v.Decided = timeutil.TimeStampNow()
		if decided, err := actions_model.DecideRunJobValidation(ctx, v); err != nil {
			return err
		} else if !decided {
			return util.NewInvalidArgumentErrorf("job %d has already been decided", job.ID)
		}
		if finished, err := finishManualValidationJob(ctx, job, util.Iif(approve, actions_model.StatusSuccess, actions_model.StatusFailure)); err != nil {
			return err
		} else if !finished {
			return util.NewInvalidArgumentErrorf("job %d is not waiting for a validation", job.ID)
		}
		return nil
	}); err != nil {
		return err
	}

	notifyAndEmitFinishedJobs(ctx, []*actions_model.ActionRunJob{job})
	return nil
}
